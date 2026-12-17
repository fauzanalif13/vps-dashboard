package panel

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// ============================================================================
// Klien internal untuk layanan terminal (vpsdash-term) lewat unix socket:
// daftar sesi, buat sesi baru, dan kirim input ke sesi yang sedang berjalan
// lewat WebSocket /attach yang sudah ada. Dipakai bot WhatsApp agar pesan
// dengan awalan "!" diteruskan langsung ke shell atau Claude Code.
// ============================================================================

type termSessionInfo struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Actor   string `json:"actor"`
	Started int64  `json:"started"`
	Alive   bool   `json:"alive"`
	Code    int    `json:"code"`
	Clients int    `json:"clients"`
}

func (n *notifyService) termClient() *http.Client {
	sock := n.s.opt.TermSocket
	d := net.Dialer{Timeout: 2 * time.Second}
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				if sock == "" {
					return nil, errors.New("socket terminal belum diatur")
				}
				return d.DialContext(ctx, "unix", sock)
			},
			DisableCompression: true,
		},
	}
}

func (n *notifyService) listTermSessions(ctx context.Context) ([]termSessionInfo, error) {
	if n.s.opt.TermSocket == "" {
		return nil, errors.New("layanan terminal tidak tersedia")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://term/sessions", nil)
	if err != nil {
		return nil, err
	}
	resp, err := n.termClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("layanan terminal belum berjalan: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("layanan terminal HTTP %d", resp.StatusCode)
	}
	var out struct {
		Sessions []termSessionInfo `json:"sessions"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out.Sessions, nil
}

func (n *notifyService) createTermSession(ctx context.Context, kind, title string) (termSessionInfo, error) {
	var out termSessionInfo
	if n.s.opt.TermSocket == "" {
		return out, errors.New("layanan terminal tidak tersedia")
	}
	// Sesi Claude Code dari WhatsApp langsung auto-trust folder home agar
	// tidak berhenti di pertanyaan "Trust this folder".
	if kind == "claude" {
		tctx, tcancel := context.WithTimeout(ctx, 5*time.Second)
		if terr := n.s.agentCall(tctx, "claude.trust", map[string]any{}, nil); terr != nil && n.s.log != nil {
			n.s.log.Warn("claude trust", "err", terr)
		}
		tcancel()
	}
	body, _ := json.Marshal(map[string]any{"kind": kind, "title": title, "cols": 120, "rows": 32})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://term/sessions", bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-VD-Actor", "wa-bot")
	resp, err := n.termClient().Do(req)
	if err != nil {
		return out, fmt.Errorf("layanan terminal belum berjalan: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		if e.Error != "" {
			return out, errors.New(e.Error)
		}
		return out, fmt.Errorf("layanan terminal HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return out, err
	}
	return out, nil
}

// killTermSession menutup/hentikan sesi terminal lewat layanan terminal.
func (n *notifyService) killTermSession(ctx context.Context, sessionID string) error {
	if n.s.opt.TermSocket == "" {
		return errors.New("layanan terminal tidak tersedia")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://term/sessions/"+url.PathEscape(sessionID)+"/kill", nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-VD-Actor", "wa-bot")
	resp, err := n.termClient().Do(req)
	if err != nil {
		return fmt.Errorf("layanan terminal belum berjalan: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		if e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("layanan terminal HTTP %d", resp.StatusCode)
	}
	return nil
}

// sendTermInput attaches briefly to a terminal session over WebSocket and
// types text followed by Enter into its PTY. Text and Enter are sent as two
// separate frames with a short pause in between: Claude Code treats a whole
// burst of characters arriving at once as a paste, so a "\r" appended to the
// same frame gets swallowed as part of the paste and the prompt just sits in
// the input box without ever being submitted. Sending Enter as its own frame
// afterwards submits it reliably (works for both bash and Claude Code).
func (n *notifyService) sendTermInput(ctx context.Context, sessionID, text, kind string, waitReady bool) error {
	sock := n.s.opt.TermSocket
	if sock == "" {
		return errors.New("layanan terminal tidak tersedia")
	}
	d := net.Dialer{Timeout: 2 * time.Second}
	conn, err := d.DialContext(ctx, "unix", sock)
	if err != nil {
		return fmt.Errorf("layanan terminal belum berjalan: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	keyBytes := make([]byte, 16)
	_, _ = rand.Read(keyBytes)
	key := base64.StdEncoding.EncodeToString(keyBytes)
	req := fmt.Sprintf("GET /sessions/%s/attach HTTP/1.1\r\nHost: term\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", sessionID, key)
	if _, err := conn.Write([]byte(req)); err != nil {
		return err
	}
	br := bufio.NewReaderSize(conn, 64<<10)
	httpReq, _ := http.NewRequest(http.MethodGet, "http://term/", nil)
	resp, err := http.ReadResponse(br, httpReq)
	if err != nil {
		return fmt.Errorf("gagal menyambung ke sesi terminal: %v", err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		return fmt.Errorf("sesi terminal menolak sambungan (HTTP %d)", resp.StatusCode)
	}
	// Drain the replay frame (the service sends the screen buffer first), so
	// our input is not stuck behind it in the server's write queue.
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if waitReady {
		// Sesi Claude Code yang baru dibuat butuh waktu untuk memulai dan
		// memasang mode input mentah. Tunggu sampai output awalnya selesai
		// (tidak ada frame baru selama jeda singkat) supaya pesan pertama
		// tidak hilang/terbuang saat startup, dengan batas waktu total.
		deadline := time.Now().Add(7 * time.Second)
		gotOutput := false
		for time.Now().Before(deadline) {
			_ = conn.SetReadDeadline(time.Now().Add(600 * time.Millisecond))
			op, payload, rerr := readWSFrame(br)
			if rerr != nil {
				if ne, ok := rerr.(net.Error); ok && ne.Timeout() {
					if gotOutput {
						break
					}
					continue
				}
				break
			}
			if op == 0x8 || op == 0x1 {
				break
			}
			if op == 0x2 && len(payload) > 0 {
				gotOutput = true
			}
		}
	} else {
		for i := 0; i < 8; i++ {
			op, _, err := readWSFrame(br)
			if err != nil || op == 0x1 || op == 0x8 {
				break
			}
			if op == 0x2 {
				break
			}
		}
	}
	_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
	// Type the text first, let the terminal/Claude Code finish ingesting it,
	// then press Enter as a separate frame so it is not folded into a paste.
	if err := writeWSFrame(conn, 0x2, []byte(text)); err != nil {
		return err
	}
	delay := 120 * time.Millisecond
	if kind == "claude" {
		delay = 350 * time.Millisecond
	}
	time.Sleep(delay)
	if err := writeWSFrame(conn, 0x2, []byte("\r")); err != nil {
		return err
	}
	time.Sleep(250 * time.Millisecond)
	_ = writeWSFrame(conn, 0x8, nil)
	return nil
}

func readWSFrame(br *bufio.Reader) (byte, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(br, h[:]); err != nil {
		return 0, nil, err
	}
	fin := h[0]&0x80 != 0
	op := h[0] & 0x0f
	masked := h[1]&0x80 != 0
	n := uint64(h[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(br, b[:]); err != nil {
			return 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(br, b[:]); err != nil {
			return 0, nil, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if n > 4<<20 {
		return 0, nil, errors.New("frame websocket terlalu besar")
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(br, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(br, payload); err != nil {
		return 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	_ = fin
	return op, payload, nil
}

func writeWSFrame(conn net.Conn, op byte, payload []byte) error {
	hdr := make([]byte, 0, 14+len(payload))
	hdr = append(hdr, 0x80|op)
	n := len(payload)
	switch {
	case n < 126:
		hdr = append(hdr, 0x80|byte(n))
	case n <= 0xffff:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 0x80|127)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		hdr = append(hdr, b[:]...)
	}
	var mask [4]byte
	_, _ = rand.Read(mask[:])
	hdr = append(hdr, mask[:]...)
	for i, c := range payload {
		hdr = append(hdr, c^mask[i%4])
	}
	_, err := conn.Write(hdr)
	return err
}
