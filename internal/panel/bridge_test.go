package panel

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newBridgeTestServer(t *testing.T) (*Server, *httptest.Server, string) {
	t.Helper()
	s, dir := newAssistantTestServer(t)
	s.opt.DataDir = dir
	s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := http.NewServeMux()
	mux.Handle("/api/bridge/", s.feature([]string{"assistant"}, http.HandlerFunc(s.handleBridge)))
	ts := httptest.NewServer(s.headers(s.hostCheck(mux)))
	t.Cleanup(ts.Close)
	return s, ts, dir
}

func bridgeReq(t *testing.T, ts *httptest.Server, method, path, token string, body any) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, ts.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestBridgeAuthAndToken(t *testing.T) {
	s, ts, dir := newBridgeTestServer(t)
	if code, _ := bridgeReq(t, ts, "GET", "/api/bridge/chats", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", code)
	}
	tok := s.bridgeToken()
	if len(tok) < 32 {
		t.Fatalf("token terlalu pendek: %q", tok)
	}
	info, err := os.Stat(filepath.Join(dir, "bridge-token"))
	if err != nil {
		t.Fatalf("token file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("token mode = %o", info.Mode().Perm())
	}
	if code, b := bridgeReq(t, ts, "GET", "/api/bridge/chats", tok, nil); code != 200 || !strings.Contains(string(b), `"chats"`) {
		t.Fatalf("chats = %d %s", code, b)
	}
}

func TestBridgeChatsAndMCP(t *testing.T) {
	s, ts, _ := newBridgeTestServer(t)
	s.assistant.store.ensureChat("wa-628111222333", "wa")
	if _, err := s.assistant.store.appendMessage("wa-628111222333", AssistantMessage{Role: "user", Text: "halo dari WA", Source: "wa"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.assistant.store.appendMessage("wa-628111222333", AssistantMessage{Role: "assistant", Text: "halo juga", Source: "wa"}); err != nil {
		t.Fatal(err)
	}
	tok := s.bridgeToken()

	// GET /chats
	code, b := bridgeReq(t, ts, "GET", "/api/bridge/chats", tok, nil)
	if code != 200 || !strings.Contains(string(b), "wa-628111222333") {
		t.Fatalf("chats = %d %s", code, b)
	}

	// GET /chat
	code, b = bridgeReq(t, ts, "GET", "/api/bridge/chat?id=wa-628111222333", tok, nil)
	if code != 200 || !strings.Contains(string(b), "halo dari WA") || !strings.Contains(string(b), `"total":2`) {
		t.Fatalf("chat read = %d %s", code, b)
	}

	// POST /chat (sendWa=false: jangan sentuh WA gateway)
	code, b = bridgeReq(t, ts, "POST", "/api/bridge/chat", tok, map[string]any{
		"chatId": "wa-628111222333", "text": "balasan terminal", "sendWa": false,
	})
	if code != 200 || !strings.Contains(string(b), `"ok":true`) {
		t.Fatalf("chat post = %d %s", code, b)
	}
	chat, _ := s.assistant.store.chat("wa-628111222333")
	if len(chat.Messages) != 3 || chat.Messages[2].Source != "terminal" || chat.Messages[2].Text != "balasan terminal" {
		t.Fatalf("appended chat = %+v", chat.Messages)
	}

	// MCP initialize
	code, b = bridgeReq(t, ts, "POST", "/api/bridge/mcp", tok, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-06-18"},
	})
	if code != 200 || !strings.Contains(string(b), "vpsdash-assistant") {
		t.Fatalf("initialize = %d %s", code, b)
	}

	// MCP notification -> 202 tanpa body
	code, b = bridgeReq(t, ts, "POST", "/api/bridge/mcp", tok, map[string]any{
		"jsonrpc": "2.0", "method": "notifications/initialized",
	})
	if code != http.StatusAccepted || len(bytes.TrimSpace(b)) != 0 {
		t.Fatalf("notification = %d %q", code, b)
	}

	// MCP tools/list
	code, b = bridgeReq(t, ts, "POST", "/api/bridge/mcp", tok, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/list",
	})
	if code != 200 || !strings.Contains(string(b), "assistant_chat_read") || !strings.Contains(string(b), "drive_create_folder") {
		t.Fatalf("tools/list = %d %s", code, b)
	}

	// MCP tools/call assistant_chat_read
	code, b = bridgeReq(t, ts, "POST", "/api/bridge/mcp", tok, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "assistant_chat_read", "arguments": map[string]any{"chatId": "wa-628111222333", "since": 2}},
	})
	if code != 200 || !strings.Contains(string(b), "balasan terminal") || !strings.Contains(string(b), `"isError":false`) {
		t.Fatalf("tools/call = %d %s", code, b)
	}

	// REST tool endpoint
	code, b = bridgeReq(t, ts, "POST", "/api/bridge/tool", tok, map[string]any{
		"name": "assistant_chats", "arguments": map[string]any{"source": "wa"},
	})
	if code != 200 || !strings.Contains(string(b), `"ok":true`) || !strings.Contains(string(b), "wa-628111222333") {
		t.Fatalf("tool = %d %s", code, b)
	}
}
