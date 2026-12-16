package hostwatch

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// encodeProjectPath mirrors how Claude Code names its transcript folders:
// every character that is not a letter or digit becomes '-'.
func encodeProjectPath(cwd string) string {
	var b strings.Builder
	for _, r := range cwd {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return strings.TrimRight(b.String(), "-")
}

type transcriptCache struct {
	size    int64
	mtime   int64
	summary string
}

// claudeActivity returns the modification time of the active transcript and a
// short preview of the latest assistant message. Results are cached by
// size+mtime so polling stays cheap.
func (w *watcher) claudeActivity(cwd string) (int64, string) {
	dir := filepath.Join(w.claudeDir, "projects", encodeProjectPath(cwd))
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0, ""
	}
	var newest string
	var newestMod time.Time
	var newestSize int64
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if newest == "" || info.ModTime().After(newestMod) {
			newest, newestMod, newestSize = filepath.Join(dir, e.Name()), info.ModTime(), info.Size()
		}
	}
	if newest == "" {
		return 0, ""
	}
	if w.transcriptCache == nil {
		w.transcriptCache = map[string]transcriptCache{}
	}
	c := w.transcriptCache[newest]
	if c.size != newestSize || c.mtime != newestMod.UnixNano() {
		sum := tailAssistantSummary(newest)
		if rs := []rune(sum); len(rs) > 400 {
			sum = string(rs[:400]) + "…"
		}
		c = transcriptCache{size: newestSize, mtime: newestMod.UnixNano(), summary: sum}
		w.transcriptCache[newest] = c
	}
	return newestMod.Unix(), c.summary
}

// tailAssistantSummary reads the end of a transcript and returns the last
// assistant text message.
func tailAssistantSummary(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	const maxRead = 512 << 10
	off := int64(0)
	if fi.Size() > maxRead {
		off = fi.Size() - maxRead
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return ""
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 2<<20)
	var lines [][]byte
	for sc.Scan() {
		b := bytes.TrimSpace(sc.Bytes())
		if len(b) > 0 {
			lines = append(lines, append([]byte(nil), b...))
		}
	}
	// If we started in the middle of a line, drop the first partial one.
	if off > 0 && len(lines) > 1 {
		lines = lines[1:]
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if txt := previewTextFromLine(lines[i]); txt != "" {
			return txt
		}
	}
	return ""
}

// previewTextFromLine gives a short description of the newest assistant
// activity, falling back to thinking or tool_use while Claude is still
// working (before a final text block exists).
func previewTextFromLine(line []byte) string {
	if txt := assistantTextFromLine(line); txt != "" {
		return txt
	}
	var m struct {
		Type        string `json:"type"`
		IsSidechain bool   `json:"isSidechain"`
		Message     struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &m) != nil || m.IsSidechain {
		return ""
	}
	if m.Type != "assistant" && m.Message.Role != "assistant" {
		return ""
	}
	var blocks []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Thinking string `json:"thinking"`
		Name     string `json:"name"`
		Input    struct {
			Command     string `json:"command"`
			Description string `json:"description"`
			FilePath    string `json:"file_path"`
		} `json:"input"`
	}
	if json.Unmarshal(m.Message.Content, &blocks) != nil {
		return ""
	}
	for i := len(blocks) - 1; i >= 0; i-- {
		b := blocks[i]
		switch b.Type {
		case "text":
			if s := strings.TrimSpace(b.Text); s != "" {
				return s
			}
		case "tool_use":
			arg := b.Input.Description
			if arg == "" {
				arg = b.Input.FilePath
			}
			if arg == "" {
				arg = b.Input.Command
			}
			if len([]rune(arg)) > 120 {
				arg = string([]rune(arg)[:120]) + "…"
			}
			arg = strings.Join(strings.Fields(arg), " ")
			if b.Name != "" && arg != "" {
				return b.Name + ": " + arg
			}
			if b.Name != "" {
				return b.Name
			}
		case "thinking":
			if s := oneLine(b.Thinking, 140); s != "" {
				return s
			}
		}
	}
	return ""
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

func assistantTextFromLine(line []byte) string {
	var m struct {
		Type        string `json:"type"`
		IsSidechain bool   `json:"isSidechain"`
		Message     struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &m) != nil {
		return ""
	}
	if m.Type != "assistant" && m.Message.Role != "assistant" {
		return ""
	}
	if m.IsSidechain {
		return ""
	}
	if len(m.Message.Content) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(m.Message.Content, &s) == nil {
		return strings.TrimSpace(s)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(m.Message.Content, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			parts = append(parts, strings.TrimSpace(b.Text))
		}
	}
	return strings.Join(parts, "\n")
}

// lastAssistantText returns the full text of the last assistant message in a
// transcript file (used by the Stop hook).
func lastAssistantText(path string) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 128*1024), 8<<20)
	var last string
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if txt := assistantTextFromLine(line); txt != "" {
			last = txt
		}
	}
	return strings.TrimSpace(last)
}
