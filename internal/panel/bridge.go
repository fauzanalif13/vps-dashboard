package panel

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ============================================================================
// Jembatan AI Assistant <-> terminal (Claude Code / CLI) di VPS yang sama.
//
// Endpoint di bawah /api/bridge/ memakai token Bearer (VD_BRIDGE_TOKEN atau
// file bridge-token di volume panel), bukan cookie sesi, sehingga bisa
// dipanggil dari host lewat 127.0.0.1:24817 tanpa login dashboard. Endpoint:
//
//   GET  /api/bridge/health  -> status
//   GET  /api/bridge/chats   -> daftar percakapan (termasuk chat WA wa-<nomor>)
//   GET  /api/bridge/chat    -> baca pesan (?id=...&since=...&limit=...)
//   POST /api/bridge/chat    -> tambah pesan (opsional kirim ke WA)
//   GET  /api/bridge/tools   -> daftar tool yang sama dengan AI Assistant
//   POST /api/bridge/tool    -> jalankan satu tool
//   POST /api/bridge/journal -> tambah satu entri ke log harian Drive "8. LOGS"
//   POST /api/bridge/mcp     -> server MCP Streamable HTTP (JSON-RPC 2.0)
//
// Dengan begitu Claude Code di terminal bisa membaca percakapan WhatsApp milik
// AI Assistant, membalas ke chat yang sama, dan memakai tool Google Drive/
// Calendar/Maps/Notifikasi/MCP yang sudah tersambung di AI Assistant.
// ============================================================================

const bridgeMaxBody = 1 << 20 // 1 MiB

func (s *Server) bridgeToken() string {
	if t := strings.TrimSpace(os.Getenv("VD_BRIDGE_TOKEN")); t != "" {
		return t
	}
	s.bridgeMu.Lock()
	defer s.bridgeMu.Unlock()
	if s.bridgeTok != "" {
		return s.bridgeTok
	}
	dir := strings.TrimSpace(s.opt.DataDir)
	if dir == "" {
		return ""
	}
	p := filepath.Join(dir, "bridge-token")
	if b, err := os.ReadFile(p); err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			s.bridgeTok = t
			return t
		}
	}
	t := randomID(32)
	if err := os.WriteFile(p, []byte(t+"\n"), 0o600); err != nil {
		s.log.Warn("bridge: gagal menyimpan token", "err", err)
		return ""
	}
	s.bridgeTok = t
	return t
}

func (s *Server) bridgeAuthorized(r *http.Request) bool {
	tok := s.bridgeToken()
	if tok == "" {
		return false
	}
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "Bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(h[len(prefix):])), []byte(tok)) == 1
}

func (s *Server) handleBridge(w http.ResponseWriter, r *http.Request) {
	if !s.bridgeAuthorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="vpsdash-bridge"`)
		writeErr(w, http.StatusUnauthorized, "token bridge tidak valid")
		return
	}
	if s.assistant == nil {
		writeErr(w, http.StatusServiceUnavailable, "AI Assistant belum siap")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/bridge")
	switch {
	case path == "/health" && r.Method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"ok": true, "assistant": true})
	case path == "/chats" && r.Method == http.MethodGet:
		s.bridgeChats(w, r)
	case path == "/chat" && r.Method == http.MethodGet:
		s.bridgeChatReadHTTP(w, r)
	case path == "/chat" && r.Method == http.MethodPost:
		s.bridgeChatPostHTTP(w, r)
	case path == "/tools" && r.Method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"tools": s.bridgeMCPTools()})
	case path == "/tool" && r.Method == http.MethodPost:
		s.bridgeToolCallHTTP(w, r)
	case path == "/journal" && r.Method == http.MethodPost:
		s.bridgeJournalHTTP(w, r)
	case path == "/mcp":
		s.bridgeMCP(w, r)
	default:
		writeErr(w, http.StatusNotFound, "endpoint bridge tidak dikenal")
	}
}

// ---------- chats ----------

type bridgeChatSummary struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Source  string `json:"source,omitempty"`
	Created int64  `json:"created"`
	Updated int64  `json:"updated"`
	Count   int    `json:"count"`
	Preview string `json:"preview"`
}

func (s *Server) bridgeChatSummaries(source string, limit int) []bridgeChatSummary {
	source = strings.ToLower(strings.TrimSpace(source))
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	chats := s.assistant.store.chats()
	out := make([]bridgeChatSummary, 0, len(chats))
	for _, c := range chats {
		if source != "" && !strings.EqualFold(c.Source, source) {
			continue
		}
		preview := ""
		for i := len(c.Messages) - 1; i >= 0; i-- {
			if t := strings.TrimSpace(c.Messages[i].Text); t != "" {
				preview = clipRunes(t, 160)
				break
			}
		}
		title := strings.TrimSpace(c.Title)
		if title == "" {
			title = "Percakapan baru"
		}
		out = append(out, bridgeChatSummary{
			ID: c.ID, Title: title, Source: c.Source, Created: c.Created, Updated: c.Updated,
			Count: len(c.Messages), Preview: preview,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (s *Server) bridgeChats(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := argInt(map[string]any{"limit": q.Get("limit")}, "limit", 50)
	writeJSON(w, 200, map[string]any{"chats": s.bridgeChatSummaries(q.Get("source"), limit)})
}

func (s *Server) bridgeReadChatData(args map[string]any) (map[string]any, error) {
	chatID := argStr(args, "chatId")
	chats := s.assistant.store.chats()
	var chat AssistantChat
	found := false
	if chatID == "" {
		if len(chats) > 0 {
			chat = chats[0]
			found = true
		}
	} else {
		for _, c := range chats {
			if c.ID == chatID {
				chat = c
				found = true
				break
			}
		}
	}
	if !found {
		if chatID == "" {
			return nil, errors.New("belum ada percakapan")
		}
		return nil, fmt.Errorf("percakapan %q tidak ditemukan", chatID)
	}
	total := len(chat.Messages)
	limit := argInt(args, "limit", 50)
	if limit < 1 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	start := 0
	if _, ok := args["since"]; ok {
		start = argInt(args, "since", 0)
		if start < 0 {
			start = 0
		}
		if start > total {
			start = total
		}
	} else if total > limit {
		start = total - limit
	}
	end := start + limit
	if end > total {
		end = total
	}
	loc, err := time.LoadLocation(assistantDefaultTZ(s))
	if err != nil {
		loc = time.Local
	}
	msgs := make([]map[string]any, 0, end-start)
	for i := start; i < end; i++ {
		m := chat.Messages[i]
		item := map[string]any{
			"index": i, "ts": m.TS, "time": time.Unix(m.TS, 0).In(loc).Format("2006-01-02 15:04"),
			"role": m.Role, "text": m.Text, "source": m.Source,
		}
		if m.ID != "" {
			item["id"] = m.ID
		}
		if m.Model != "" {
			item["model"] = m.Model
		}
		if m.Error != "" {
			item["error"] = m.Error
		}
		if len(m.Tools) > 0 {
			names := make([]string, 0, len(m.Tools))
			for _, t := range m.Tools {
				names = append(names, t.Name)
			}
			item["tools"] = names
		}
		msgs = append(msgs, item)
	}
	return map[string]any{
		"chat": map[string]any{
			"id": chat.ID, "title": chat.Title, "source": chat.Source,
			"created": chat.Created, "updated": chat.Updated,
		},
		"total": total, "start": start, "next": end, "messages": msgs,
	}, nil
}

func (s *Server) bridgeChatReadHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	args := map[string]any{}
	if id := q.Get("id"); id != "" {
		args["chatId"] = id
	}
	if v := q.Get("since"); v != "" {
		args["since"] = v
	}
	if v := q.Get("limit"); v != "" {
		args["limit"] = v
	}
	out, err := s.bridgeReadChatData(args)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, out)
}

// bridgeSendChat appends a message written from the terminal to a chat. For
// WA chats (id "wa-<phone>") the text is also sent through the WhatsApp
// gateway unless sendWa=false, so the conversation stays in sync both ways.
func (s *Server) bridgeSendChat(ctx context.Context, args map[string]any) (map[string]any, error) {
	text := strings.TrimSpace(argRawStr(args, "text"))
	if text == "" {
		return nil, errors.New("text wajib diisi")
	}
	if len([]rune(text)) > 12000 {
		return nil, errors.New("pesan terlalu panjang (maks. 12000 karakter)")
	}
	role := strings.ToLower(strings.TrimSpace(argStr(args, "role")))
	if role == "" {
		role = "assistant"
	}
	if role != "user" && role != "assistant" {
		return nil, errors.New("role harus user atau assistant")
	}
	chatID := argStr(args, "chatId")
	if chatID == "" {
		chat := s.assistant.store.createChat("web")
		chatID = chat.ID
	} else {
		src := "web"
		if strings.HasPrefix(chatID, "wa-") {
			src = "wa"
		}
		s.assistant.store.ensureChat(chatID, src)
	}
	mu := s.assistant.chatLock(chatID)
	mu.Lock()
	saved, err := s.assistant.store.appendMessage(chatID, AssistantMessage{
		TS: nowUnix(), Role: role, Text: text, Source: "terminal",
	})
	mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := map[string]any{"ok": true, "chatId": chatID}
	if len(saved.Messages) > 0 {
		out["message"] = saved.Messages[len(saved.Messages)-1]
	}
	if strings.HasPrefix(chatID, "wa-") {
		send := true
		if v, ok := argBoolOpt(args, "sendWa"); ok {
			send = v
		}
		if send {
			phone := strings.TrimPrefix(chatID, "wa-")
			switch {
			case s.notify == nil:
				out["waSent"] = false
				out["waError"] = "layanan WhatsApp belum siap"
			default:
				target, _, terr := normalizeChatTarget(phone)
				if terr != nil {
					out["waSent"] = false
					out["waError"] = terr.Error()
					break
				}
				c, cancel := context.WithTimeout(ctx, 45*time.Second)
				werr := s.notify.wa.sendText(c, target, text)
				cancel()
				if werr != nil {
					out["waSent"] = false
					out["waError"] = werr.Error()
				} else {
					out["waSent"] = true
				}
			}
		}
	}
	return out, nil
}

func (s *Server) bridgeChatPostHTTP(w http.ResponseWriter, r *http.Request) {
	var q struct {
		ChatID string `json:"chatId"`
		Text   string `json:"text"`
		Role   string `json:"role"`
		SendWA *bool  `json:"sendWa"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, bridgeMaxBody)).Decode(&q); err != nil {
		writeErr(w, 400, "data tidak valid")
		return
	}
	args := map[string]any{"chatId": q.ChatID, "text": q.Text, "role": q.Role}
	if q.SendWA != nil {
		args["sendWa"] = *q.SendWA
	}
	out, err := s.bridgeSendChat(r.Context(), args)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, out)
}

// ---------- tools ----------

func (s *Server) bridgeMCPTools() []map[string]any {
	tools := []map[string]any{
		{
			"name": "assistant_chats",
			"description": "Daftar percakapan AI Assistant di VPS ini (termasuk chat WhatsApp ber-id wa-<nomor>), terbaru dulu: id, judul, sumber, jumlah pesan, cuplikan terakhir.",
			"inputSchema": toolSchema(map[string]any{
				"source": pStr("Filter sumber: wa atau web (opsional)"),
				"limit":  pInt("Jumlah maksimal (1–100, bawaan 50)"),
			}),
		},
		{
			"name": "assistant_chat_read",
			"description": "Baca pesan sebuah percakapan AI Assistant (chat WhatsApp/web) untuk sinkronisasi konteks dengan terminal. Tanpa chatId = percakapan terbaru. Pakai since = nilai next dari panggilan sebelumnya untuk mengambil pesan baru saja.",
			"inputSchema": toolSchema(map[string]any{
				"chatId": pStr("ID percakapan, mis. wa-6281222444299 (opsional; kosong = terbaru)"),
				"since":  pInt("Indeks awal pesan (0-based, inklusif). Kosong = ambil yang terbaru"),
				"limit":  pInt("Jumlah pesan (1–200, bawaan 50)"),
			}),
		},
		{
			"name": "assistant_chat_send",
			"description": "Tambahkan pesan terminal ke percakapan AI Assistant (sumber 'terminal'). Untuk chat wa-<nomor>, pesan juga dikirim ke WhatsApp nomor itu secara bawaan (kirim sendWa=false untuk hanya menyimpan).",
			"inputSchema": toolSchema(map[string]any{
				"chatId": pStr("ID percakapan tujuan; kosong = buat percakapan web baru"),
				"text":   pStr("Isi pesan"),
				"role":   pStr("Peran pesan: assistant (bawaan) atau user"),
				"sendWa": pBool("Kirim juga via WhatsApp untuk chat wa-* (bawaan: true)"),
			}, "text"),
		},
	}
	for _, t := range s.assistantTools() {
		tools = append(tools, map[string]any{
			"name": t.Name, "description": t.Description, "inputSchema": t.Parameters,
		})
	}
	return tools
}

// bridgeExecTool runs one bridge/assistant tool and returns the JSON text
// result (same shape as the AI Assistant function-calling tools).
func (s *Server) bridgeExecTool(ctx context.Context, name string, args map[string]any) (string, error) {
	if args == nil {
		args = map[string]any{}
	}
	fail := func(err error) (string, error) {
		b, _ := json.Marshal(map[string]any{"error": err.Error()})
		return string(b), err
	}
	switch name {
	case "assistant_chats":
		b, _ := json.Marshal(map[string]any{
			"chats": s.bridgeChatSummaries(argStr(args, "source"), argInt(args, "limit", 50)),
		})
		return string(b), nil
	case "assistant_chat_read":
		out, err := s.bridgeReadChatData(args)
		if err != nil {
			return fail(err)
		}
		b, _ := json.Marshal(out)
		return string(b), nil
	case "assistant_chat_send":
		out, err := s.bridgeSendChat(ctx, args)
		if err != nil {
			return fail(err)
		}
		b, _ := json.Marshal(out)
		return string(b), nil
	}
	return s.runAssistantTool(ctx, name, args)
}

func (s *Server) bridgeToolCallHTTP(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, bridgeMaxBody)).Decode(&q); err != nil {
		writeErr(w, 400, "data tidak valid")
		return
	}
	name := strings.TrimSpace(q.Name)
	if name == "" {
		writeErr(w, 400, "name wajib diisi")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 150*time.Second)
	defer cancel()
	text, err := s.bridgeExecTool(ctx, name, q.Arguments)
	resp := map[string]any{"ok": err == nil}
	if json.Valid([]byte(text)) {
		resp["result"] = json.RawMessage(text)
	} else {
		resp["result"] = text
	}
	if err != nil {
		resp["error"] = err.Error()
	}
	writeJSON(w, 200, resp)
}

// bridgeJournalHTTP menambahkan catatan dari terminal (mis. hook Claude Code)
// ke berkas log harian di folder Drive "0. AI ASSISTANT/8. LOGS".
func (s *Server) bridgeJournalHTTP(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Source  string `json:"source"`
		Actor   string `json:"actor"`
		Session string `json:"session"`
		CWD     string `json:"cwd"`
		Text    string `json:"text"`
		Time    int64  `json:"time"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, bridgeMaxBody)).Decode(&q); err != nil {
		writeErr(w, 400, "data tidak valid")
		return
	}
	text := strings.TrimSpace(q.Text)
	if text == "" {
		writeErr(w, 400, "text wajib diisi")
		return
	}
	text = clipRunes(text, 30000)
	actor := strings.TrimSpace(q.Actor)
	if actor == "" {
		actor = "Claude Code"
	}
	if cwd := strings.TrimSpace(q.CWD); cwd != "" {
		actor += " · " + cwd
	}
	if sid := strings.TrimSpace(q.Session); sid != "" {
		if len(sid) > 8 {
			sid = sid[:8]
		}
		actor += " · sesi " + sid
	}
	source := strings.TrimSpace(q.Source)
	if source == "" {
		source = "terminal"
	}
	t := time.Now()
	if q.Time > 0 {
		t = time.Unix(q.Time, 0)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	err := s.assistantJournalAppend(ctx, assistantJournalEntry{
		Time: t, Kind: source, Actor: actor, Body: text,
	})
	if err != nil {
		writeErr(w, 502, "gagal menulis log Drive: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- MCP (Streamable HTTP, JSON-RPC 2.0) ----------

type bridgeRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func writeBridgeRPC(w http.ResponseWriter, id string, result any, rpcErr *bridgeRPCError) {
	if id == "" {
		id = "null"
	}
	w.Header().Set("Content-Type", "application/json")
	resp := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id)}
	if rpcErr != nil {
		resp["error"] = rpcErr
	} else {
		resp["result"] = result
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) bridgeMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		// Stateless server: no standalone SSE stream.
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, bridgeMaxBody))
	if err != nil {
		writeErr(w, 400, "body tidak terbaca")
		return
	}
	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeBridgeRPC(w, "null", nil, &bridgeRPCError{Code: -32700, Message: "JSON tidak valid"})
		return
	}
	id := strings.TrimSpace(string(req.ID))
	if id == "" || id == "null" || strings.HasPrefix(req.Method, "notifications/") {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if req.Method == "" {
		writeBridgeRPC(w, id, nil, &bridgeRPCError{Code: -32600, Message: "method wajib diisi"})
		return
	}

	var result any
	var rpcErr *bridgeRPCError
	switch req.Method {
	case "initialize":
		proto := "2025-06-18"
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		switch p.ProtocolVersion {
		case "2025-06-18", "2025-03-26", "2024-11-05":
			proto = p.ProtocolVersion
		}
		result = map[string]any{
			"protocolVersion": proto,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "vpsdash-assistant", "version": "1.0.0"},
			"instructions": "Jembatan ke AI Assistant VPS (vps-dashboard). Gunakan assistant_chats/assistant_chat_read/assistant_chat_send untuk membaca dan menyinkronkan percakapan WhatsApp/web dengan terminal, serta tool drive_*/calendar_*/maps_*/whatsapp_*/notify_*/mcp_* yang sama dengan AI Assistant.",
		}
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = map[string]any{"tools": s.bridgeMCPTools()}
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || strings.TrimSpace(p.Name) == "" {
			rpcErr = &bridgeRPCError{Code: -32602, Message: "params tools/call tidak valid"}
			break
		}
		ctx, cancel := context.WithTimeout(r.Context(), 150*time.Second)
		text, terr := s.bridgeExecTool(ctx, p.Name, p.Arguments)
		cancel()
		result = map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
			"isError": terr != nil,
		}
	default:
		rpcErr = &bridgeRPCError{Code: -32601, Message: "metode tidak didukung: " + req.Method}
	}
	writeBridgeRPC(w, id, result, rpcErr)
}
