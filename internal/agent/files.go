package agent

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"vpsdash/internal/wire"
)

type fileEntry struct {
	Name   string `json:"name"`
	Type   string `json:"type"` // dir | file | link | other
	Size   int64  `json:"size"`
	Mode   string `json:"mode"`
	Perm   string `json:"perm"`
	Owner  string `json:"owner"`
	Group  string `json:"group"`
	MTime  int64  `json:"mtime"` // unix ms
	Target string `json:"target,omitempty"`
}

func entryOf(o *owners, name string, fi fs.FileInfo) fileEntry {
	e := fileEntry{Name: name, Size: fi.Size(), Mode: fi.Mode().String(), Perm: fmt.Sprintf("%04o", uint32(fi.Mode().Perm())|modeBits(fi.Mode())), MTime: fi.ModTime().UnixMilli()}
	switch {
	case fi.IsDir():
		e.Type = "dir"
	case fi.Mode()&fs.ModeSymlink != 0:
		e.Type = "link"
	case fi.Mode().IsRegular():
		e.Type = "file"
	default:
		e.Type = "other"
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		e.Owner, e.Group = o.names(st.Uid, st.Gid)
	}
	return e
}

func modeBits(m fs.FileMode) uint32 {
	var b uint32
	if m&fs.ModeSetuid != 0 {
		b |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		b |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		b |= 0o1000
	}
	return b
}

func fsErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return notFound("file atau folder tidak ditemukan")
	case errors.Is(err, fs.ErrExist):
		return conflict("sudah ada file atau folder dengan nama itu")
	case errors.Is(err, fs.ErrPermission):
		return denied("tidak ada izin di sistem file")
	case strings.Contains(err.Error(), "path escapes"):
		return denied("path keluar dari folder yang diizinkan")
	case errors.Is(err, syscall.ENOTEMPTY):
		return conflict("folder tidak kosong")
	case errors.Is(err, syscall.ENOSPC):
		return &Error{507, "disk penuh"}
	}
	var ue *Error
	if errors.As(err, &ue) {
		return err
	}
	return &Error{500, err.Error()}
}

// openRoot opens a configured root. write refuses read-only roots.
func (a *Agent) openRoot(id string, write bool) (*os.Root, Root, error) {
	r := a.cfg.get().root(id)
	if r == nil {
		return nil, Root{}, notFound("folder %q tidak ada di pengaturan", id)
	}
	if write && r.ReadOnly {
		return nil, *r, denied("folder %s diatur baca-saja di Pengaturan", r.Name)
	}
	root, err := os.OpenRoot(a.host(r.Path))
	if err != nil {
		return nil, *r, fsErr(err)
	}
	return root, *r, nil
}

func (a *Agent) freeAt(r Root) uint64 {
	_, free, _ := statfs(a.host(r.Path))
	return free
}

// adopt gives a new entry the owner of its parent folder, so files made from
// the dashboard belong to the same user as their neighbours, not to root.
func adopt(root *os.Root, rel string) {
	if os.Geteuid() != 0 {
		return
	}
	fi, err := root.Stat(path.Dir(rel))
	if err != nil {
		return
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		_ = root.Lchown(rel, int(st.Uid), int(st.Gid))
	}
}

func adoptTree(root *os.Root, rel string) {
	if os.Geteuid() != 0 {
		return
	}
	_ = fs.WalkDir(root.FS(), rel, func(p string, d fs.DirEntry, err error) error {
		if err == nil {
			adopt(root, p)
		}
		return nil
	})
}

func validName(n string) error {
	if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\x00") || len(n) > 255 {
		return bad("nama tidak valid")
	}
	return nil
}

func randSuffix() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeAtomic writes r to rel through a temporary file in the same folder.
func writeAtomic(root *os.Root, rel string, r io.Reader, mode fs.FileMode, keepOwner bool, max int64) (int64, error) {
	dir, base := path.Split(rel)
	tmp := path.Join(dir, "."+base+".vd-"+randSuffix())
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, io.LimitReader(r, max+1))
	if err == nil && n > max {
		err = &Error{413, fmt.Sprintf("file lebih besar dari batas %s", humanBytes(max))}
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = root.Remove(tmp)
		return 0, err
	}
	_ = root.Chmod(tmp, mode)
	uid, gid := -1, -1
	if keepOwner {
		if fi, err := root.Lstat(rel); err == nil {
			if st, ok := fi.Sys().(*syscall.Stat_t); ok {
				uid, gid = int(st.Uid), int(st.Gid)
			}
		}
	}
	if err := root.Rename(tmp, rel); err != nil {
		_ = root.Remove(tmp)
		return 0, err
	}
	if uid >= 0 && os.Geteuid() == 0 {
		_ = root.Lchown(rel, uid, gid)
	} else {
		adopt(root, rel)
	}
	return n, nil
}

func humanBytes(n int64) string {
	const u = 1024
	if n < u {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(u), 0
	for m := n / u; m >= u; m /= u {
		div *= u
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

type fileP struct {
	Root      string   `json:"root"`
	Path      string   `json:"path"`
	Paths     []string `json:"paths"`
	To        string   `json:"to"`
	Name      string   `json:"name"`
	Content   *string  `json:"content"`
	MTime     int64    `json:"mtime"`
	Hidden    bool     `json:"hidden"`
	Overwrite bool     `json:"overwrite"`
	Mode      string   `json:"mode"`
	Recursive bool     `json:"recursive"`
	Format    string   `json:"format"`
	Q         string   `json:"q"`
}

func fileTarget(p json.RawMessage) string {
	var q fileP
	_ = json.Unmarshal(p, &q)
	t := q.Root + ":" + q.Path
	if len(q.Paths) > 0 {
		t = q.Root + ":" + strings.Join(q.Paths, ",")
	}
	if q.Name != "" {
		t += "/" + q.Name
	}
	if q.To != "" {
		t += " → " + q.To
	}
	if len(t) > 300 {
		t = t[:300] + "…"
	}
	return t
}

func (a *Agent) registerFiles() {
	act := func(name string, min wire.Role, audit int, run func(c *Call, q *fileP) (any, error)) *Action {
		return &Action{Name: name, Min: min, Audit: audit, Target: fileTarget, Timeout: 10 * time.Minute,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q fileP
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				return run(c, &q)
			}}
	}
	a.register(
		&Action{Name: "files.roots", Min: wire.RoleOperator, Run: func(c *Call, p json.RawMessage) (any, error) {
			cfg := a.cfg.get()
			out := []map[string]any{}
			for _, r := range cfg.Roots {
				total, free, ok := statfs(a.host(r.Path))
				out = append(out, map[string]any{"id": r.ID, "name": r.Name, "path": r.Path, "readOnly": r.ReadOnly, "ok": ok, "total": total, "free": free})
			}
			return map[string]any{"roots": out, "showHidden": cfg.ShowHidden, "maxEdit": cfg.MaxEditBytes, "maxUpload": cfg.MaxUploadBytes}, nil
		}},
		act("files.list", wire.RoleOperator, auditNone, func(c *Call, q *fileP) (any, error) {
			root, r, err := a.openRoot(q.Root, false)
			if err != nil {
				return nil, err
			}
			defer root.Close()
			rel, err := relPath(q.Path)
			if err != nil {
				return nil, bad("%v", err)
			}
			f, err := root.Open(rel)
			if err != nil {
				return nil, fsErr(err)
			}
			defer f.Close()
			names, err := f.Readdirnames(-1)
			if err != nil {
				return nil, fsErr(err)
			}
			out := make([]fileEntry, 0, len(names))
			for _, n := range names {
				if !q.Hidden && strings.HasPrefix(n, ".") {
					continue
				}
				fi, err := root.Lstat(path.Join(rel, n))
				if err != nil {
					continue
				}
				e := entryOf(a.owners, n, fi)
				if e.Type == "link" {
					e.Target, _ = root.Readlink(path.Join(rel, n))
					if ti, err := root.Stat(path.Join(rel, n)); err == nil && ti.IsDir() {
						e.Type = "dirlink"
					}
				}
				out = append(out, e)
			}
			sort.Slice(out, func(i, j int) bool {
				di, dj := out[i].Type == "dir" || out[i].Type == "dirlink", out[j].Type == "dir" || out[j].Type == "dirlink"
				if di != dj {
					return di
				}
				return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
			})
			if len(out) > 5000 {
				out = out[:5000]
			}
			return map[string]any{"path": rel, "entries": out, "readOnly": r.ReadOnly, "count": len(names)}, nil
		}),
		act("files.read", wire.RoleOperator, auditSensitive, func(c *Call, q *fileP) (any, error) {
			root, _, err := a.openRoot(q.Root, false)
			if err != nil {
				return nil, err
			}
			defer root.Close()
			rel, err := relPath(q.Path)
			if err != nil || rel == "." {
				return nil, bad("path tidak valid")
			}
			fi, err := root.Stat(rel)
			if err != nil {
				return nil, fsErr(err)
			}
			if !fi.Mode().IsRegular() {
				return nil, bad("bukan file biasa")
			}
			max := a.cfg.get().MaxEditBytes
			if fi.Size() > max {
				return map[string]any{"tooBig": true, "size": fi.Size(), "max": max}, nil
			}
			b, err := root.ReadFile(rel)
			if err != nil {
				return nil, fsErr(err)
			}
			head := b
			if len(head) > 8000 {
				head = head[:8000]
			}
			binary := strings.IndexByte(string(head), 0) >= 0 || !utf8.Valid(b)
			res := map[string]any{"size": fi.Size(), "mtime": fi.ModTime().UnixMilli(), "binary": binary, "perm": fmt.Sprintf("%04o", fi.Mode().Perm())}
			if !binary {
				res["content"] = string(b)
			}
			return res, nil
		}),
		act("files.write", wire.RoleAdmin, auditChange, func(c *Call, q *fileP) (any, error) {
			if q.Content == nil {
				return nil, bad("isi file kosong")
			}
			root, _, err := a.openRoot(q.Root, true)
			if err != nil {
				return nil, err
			}
			defer root.Close()
			rel, err := relPath(q.Path)
			if err != nil || rel == "." {
				return nil, bad("path tidak valid")
			}
			if err := validName(path.Base(rel)); err != nil {
				return nil, err
			}
			mode := fs.FileMode(0o644)
			fi, err := root.Lstat(rel)
			switch {
			case err == nil:
				if !fi.Mode().IsRegular() {
					return nil, bad("hanya file biasa yang bisa disimpan")
				}
				if q.MTime == 0 && !q.Overwrite {
					return nil, conflict("file sudah ada")
				}
				if q.MTime != 0 && fi.ModTime().UnixMilli() != q.MTime && !q.Overwrite {
					return nil, conflict("file sudah diubah orang/proses lain sejak dibuka. Muat ulang, atau simpan paksa")
				}
				mode = fi.Mode().Perm()
			case errors.Is(err, fs.ErrNotExist):
			default:
				return nil, fsErr(err)
			}
			max := a.cfg.get().MaxEditBytes
			if _, err := writeAtomic(root, rel, strings.NewReader(*q.Content), mode, true, max); err != nil {
				return nil, fsErr(err)
			}
			fi, _ = root.Stat(rel)
			return map[string]any{"mtime": fi.ModTime().UnixMilli(), "size": fi.Size()}, nil
		}),
		&Action{Name: "files.upload", Min: wire.RoleAdmin, Audit: auditChange, Stream: true, Target: fileTarget, Timeout: 6 * time.Hour,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q fileP
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				if err := validName(q.Name); err != nil {
					return nil, err
				}
				root, r, err := a.openRoot(q.Root, true)
				if err != nil {
					return nil, err
				}
				defer root.Close()
				dir, err := relPath(q.Path)
				if err != nil {
					return nil, bad("%v", err)
				}
				rel := path.Join(dir, q.Name)
				if _, err := root.Lstat(rel); err == nil && !q.Overwrite {
					return nil, conflict("%s sudah ada", q.Name)
				}
				cfg := a.cfg.get()
				if c.R.ContentLength > 0 {
					if c.R.ContentLength > cfg.MaxUploadBytes {
						return nil, &Error{413, "file lebih besar dari batas upload " + humanBytes(cfg.MaxUploadBytes)}
					}
					if free := a.freeAt(r); free < uint64(c.R.ContentLength)+uint64(cfg.MinFreeBytes) {
						return nil, &Error{507, "ruang disk tidak cukup (tersisa " + humanBytes(int64(free)) + ")"}
					}
				}
				n, err := writeAtomic(root, rel, c.R.Body, 0o644, q.Overwrite, cfg.MaxUploadBytes)
				if err != nil {
					return nil, fsErr(err)
				}
				writeJSON(c.W, 200, map[string]any{"data": map[string]any{"name": q.Name, "size": n}})
				return nil, nil
			}},
		&Action{Name: "files.download", Min: wire.RoleOperator, Audit: auditSensitive, Method: http.MethodGet, Stream: true, Target: fileTarget, Timeout: 6 * time.Hour,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q fileP
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				root, _, err := a.openRoot(q.Root, false)
				if err != nil {
					return nil, err
				}
				defer root.Close()
				paths := q.Paths
				if len(paths) == 0 {
					paths = []string{q.Path}
				}
				rels := make([]string, 0, len(paths))
				for _, x := range paths {
					rel, err := relPath(x)
					if err != nil {
						return nil, bad("%v", err)
					}
					rels = append(rels, rel)
				}
				if len(rels) == 1 {
					fi, err := root.Stat(rels[0])
					if err != nil {
						return nil, fsErr(err)
					}
					if fi.Mode().IsRegular() {
						f, err := root.Open(rels[0])
						if err != nil {
							return nil, fsErr(err)
						}
						defer f.Close()
						h := c.W.Header()
						h.Set("Content-Type", "application/octet-stream")
						h.Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
						h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(rels[0])}))
						_, _ = io.Copy(c.W, f)
						return nil, nil
					}
				}
				name := "unduhan.zip"
				if len(rels) == 1 && rels[0] != "." {
					name = path.Base(rels[0]) + ".zip"
				}
				h := c.W.Header()
				h.Set("Content-Type", "application/zip")
				h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
				zw := zip.NewWriter(c.W)
				for _, rel := range rels {
					if err := zipTree(c.Ctx, root, rel, zw); err != nil {
						return nil, err
					}
				}
				return nil, zw.Close()
			}},
		// files.view shows an image inline. The type comes from the file's
		// bytes, not its name, and only raster formats are served: an SVG
		// could carry script.
		&Action{Name: "files.view", Min: wire.RoleOperator, Audit: auditSensitive, Method: http.MethodGet, Stream: true, Target: fileTarget, Timeout: 5 * time.Minute,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q fileP
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				root, _, err := a.openRoot(q.Root, false)
				if err != nil {
					return nil, err
				}
				defer root.Close()
				rel, err := relPath(q.Path)
				if err != nil || rel == "." {
					return nil, bad("path tidak valid")
				}
				fi, err := root.Stat(rel)
				if err != nil {
					return nil, fsErr(err)
				}
				if !fi.Mode().IsRegular() {
					return nil, bad("bukan file biasa")
				}
				if fi.Size() > maxViewBytes {
					return nil, bad("gambar lebih besar dari %d MB, unduh saja", maxViewBytes>>20)
				}
				f, err := root.Open(rel)
				if err != nil {
					return nil, fsErr(err)
				}
				defer f.Close()
				head := make([]byte, 512)
				n, _ := io.ReadFull(f, head)
				ct := imageType(head[:n])
				if ct == "" {
					return nil, bad("bukan gambar yang bisa ditampilkan (PNG, JPEG, GIF, WebP, BMP)")
				}
				if _, err := f.Seek(0, io.SeekStart); err != nil {
					return nil, fsErr(err)
				}
				h := c.W.Header()
				h.Set("Content-Type", ct)
				h.Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
				h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": path.Base(rel)}))
				_, _ = io.Copy(c.W, f)
				return nil, nil
			}},
		act("files.mkdir", wire.RoleAdmin, auditChange, func(c *Call, q *fileP) (any, error) {
			root, _, err := a.openRoot(q.Root, true)
			if err != nil {
				return nil, err
			}
			defer root.Close()
			rel, err := relPath(q.Path)
			if err != nil || rel == "." {
				return nil, bad("path tidak valid")
			}
			if err := validName(path.Base(rel)); err != nil {
				return nil, err
			}
			if err := root.Mkdir(rel, 0o755); err != nil {
				return nil, fsErr(err)
			}
			adopt(root, rel)
			return nil, nil
		}),
		act("files.rename", wire.RoleAdmin, auditChange, func(c *Call, q *fileP) (any, error) {
			root, _, err := a.openRoot(q.Root, true)
			if err != nil {
				return nil, err
			}
			defer root.Close()
			from, err1 := relPath(q.Path)
			to, err2 := relPath(q.To)
			if err1 != nil || err2 != nil || from == "." || to == "." {
				return nil, bad("path tidak valid")
			}
			if err := validName(path.Base(to)); err != nil {
				return nil, err
			}
			if _, err := root.Lstat(to); err == nil {
				return nil, conflict("%s sudah ada", to)
			}
			return nil, fsErr(root.Rename(from, to))
		}),
		act("files.copy", wire.RoleAdmin, auditChange, func(c *Call, q *fileP) (any, error) {
			root, r, err := a.openRoot(q.Root, true)
			if err != nil {
				return nil, err
			}
			defer root.Close()
			from, err1 := relPath(q.Path)
			to, err2 := relPath(q.To)
			if err1 != nil || err2 != nil || from == "." || to == "." {
				return nil, bad("path tidak valid")
			}
			if to == from || strings.HasPrefix(to, from+"/") {
				return nil, bad("tidak bisa menyalin folder ke dalam dirinya sendiri")
			}
			if _, err := root.Lstat(to); err == nil {
				return nil, conflict("%s sudah ada", to)
			}
			size, _, err := treeSize(c.Ctx, root, from)
			if err != nil {
				return nil, fsErr(err)
			}
			if free := a.freeAt(r); free < uint64(size)+uint64(a.cfg.get().MinFreeBytes) {
				return nil, &Error{507, "ruang disk tidak cukup untuk menyalin " + humanBytes(size)}
			}
			return nil, fsErr(copyTree(c.Ctx, root, from, to))
		}),
		act("files.delete", wire.RoleAdmin, auditChange, func(c *Call, q *fileP) (any, error) {
			root, _, err := a.openRoot(q.Root, true)
			if err != nil {
				return nil, err
			}
			defer root.Close()
			if len(q.Paths) == 0 {
				return nil, bad("tidak ada yang dipilih")
			}
			for _, x := range q.Paths {
				rel, err := relPath(x)
				if err != nil || rel == "." {
					return nil, bad("path tidak valid: %s", x)
				}
				if err := root.RemoveAll(rel); err != nil {
					return nil, fsErr(err)
				}
			}
			return map[string]any{"deleted": len(q.Paths)}, nil
		}),
		act("files.chmod", wire.RoleAdmin, auditChange, func(c *Call, q *fileP) (any, error) {
			root, _, err := a.openRoot(q.Root, true)
			if err != nil {
				return nil, err
			}
			defer root.Close()
			m, err := strconv.ParseUint(q.Mode, 8, 32)
			if err != nil || m > 0o777 || len(q.Mode) < 3 {
				return nil, bad("mode harus angka oktal seperti 644 atau 755")
			}
			paths := q.Paths
			if len(paths) == 0 {
				paths = []string{q.Path}
			}
			for _, x := range paths {
				rel, err := relPath(x)
				if err != nil {
					return nil, bad("path tidak valid")
				}
				if !q.Recursive {
					if err := root.Chmod(rel, fs.FileMode(m)); err != nil {
						return nil, fsErr(err)
					}
					continue
				}
				err = fs.WalkDir(root.FS(), rel, func(p string, d fs.DirEntry, err error) error {
					if err != nil || d.Type()&fs.ModeSymlink != 0 {
						return err
					}
					return root.Chmod(p, fs.FileMode(m))
				})
				if err != nil {
					return nil, fsErr(err)
				}
			}
			return nil, nil
		}),
		act("files.compress", wire.RoleAdmin, auditChange, func(c *Call, q *fileP) (any, error) {
			root, r, err := a.openRoot(q.Root, true)
			if err != nil {
				return nil, err
			}
			defer root.Close()
			to, err := relPath(q.To)
			if err != nil || to == "." {
				return nil, bad("nama arsip tidak valid")
			}
			if err := validName(path.Base(to)); err != nil {
				return nil, err
			}
			if _, err := root.Lstat(to); err == nil {
				return nil, conflict("%s sudah ada", path.Base(to))
			}
			var rels []string
			var total int64
			for _, x := range q.Paths {
				rel, err := relPath(x)
				if err != nil {
					return nil, bad("path tidak valid")
				}
				n, _, err := treeSize(c.Ctx, root, rel)
				if err != nil {
					return nil, fsErr(err)
				}
				total += n
				rels = append(rels, rel)
			}
			if len(rels) == 0 {
				return nil, bad("tidak ada yang dipilih")
			}
			if free := a.freeAt(r); free < uint64(total)+uint64(a.cfg.get().MinFreeBytes) {
				return nil, &Error{507, "ruang disk mungkin tidak cukup"}
			}
			pr, pw := io.Pipe()
			go func() {
				var err error
				switch q.Format {
				case "tar.gz":
					gz := gzip.NewWriter(pw)
					tw := tar.NewWriter(gz)
					for _, rel := range rels {
						if err = tarTree(c.Ctx, root, rel, tw, nil); err != nil {
							break
						}
					}
					if err == nil {
						err = tw.Close()
					}
					if err == nil {
						err = gz.Close()
					}
				default:
					zw := zip.NewWriter(pw)
					for _, rel := range rels {
						if err = zipTree(c.Ctx, root, rel, zw); err != nil {
							break
						}
					}
					if err == nil {
						err = zw.Close()
					}
				}
				pw.CloseWithError(err)
			}()
			n, err := writeAtomic(root, to, pr, 0o644, false, 64<<30)
			pr.Close()
			if err != nil {
				return nil, fsErr(err)
			}
			return map[string]any{"size": n}, nil
		}),
		act("files.extract", wire.RoleAdmin, auditChange, func(c *Call, q *fileP) (any, error) {
			root, r, err := a.openRoot(q.Root, true)
			if err != nil {
				return nil, err
			}
			defer root.Close()
			src, err1 := relPath(q.Path)
			dst, err2 := relPath(q.To)
			if err1 != nil || err2 != nil || src == "." {
				return nil, bad("path tidak valid")
			}
			if err := root.MkdirAll(dst, 0o755); err != nil {
				return nil, fsErr(err)
			}
			adopt(root, dst)
			sub, err := root.OpenRoot(dst)
			if err != nil {
				return nil, fsErr(err)
			}
			defer sub.Close()
			budget := int64(a.freeAt(r)) - a.cfg.get().MinFreeBytes
			if budget <= 0 {
				return nil, &Error{507, "ruang disk tidak cukup"}
			}
			n, err := extract(c.Ctx, root, src, sub, budget, q.Overwrite)
			if err != nil {
				return nil, fsErr(err)
			}
			adoptTree(root, dst)
			return map[string]any{"files": n}, nil
		}),
		act("files.search", wire.RoleOperator, auditNone, func(c *Call, q *fileP) (any, error) {
			root, _, err := a.openRoot(q.Root, false)
			if err != nil {
				return nil, err
			}
			defer root.Close()
			rel, err := relPath(q.Path)
			if err != nil {
				return nil, bad("path tidak valid")
			}
			needle := strings.ToLower(strings.TrimSpace(q.Q))
			if len(needle) < 2 {
				return nil, bad("kata kunci minimal 2 huruf")
			}
			var out []map[string]any
			visited := 0
			ctx, cancel := context.WithTimeout(c.Ctx, 15*time.Second)
			defer cancel()
			_ = fs.WalkDir(root.FS(), rel, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				visited++
				if ctx.Err() != nil || visited > 200000 || len(out) >= 300 {
					return fs.SkipAll
				}
				if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git") && p != rel {
					return fs.SkipDir
				}
				if strings.Contains(strings.ToLower(d.Name()), needle) {
					t := "file"
					if d.IsDir() {
						t = "dir"
					}
					out = append(out, map[string]any{"path": p, "type": t})
				}
				return nil
			})
			if out == nil {
				out = []map[string]any{}
			}
			return map[string]any{"results": out, "visited": visited, "partial": ctx.Err() != nil || visited > 200000 || len(out) >= 300}, nil
		}),
	)
}

func treeSize(ctx context.Context, root *os.Root, rel string) (int64, int, error) {
	var size int64
	var n int
	err := fs.WalkDir(root.FS(), rel, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				size += fi.Size()
			}
		}
		n++
		return nil
	})
	return size, n, err
}

func copyTree(ctx context.Context, root *os.Root, from, to string) error {
	return fs.WalkDir(root.FS(), from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		dst := to + strings.TrimPrefix(p, from)
		fi, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			if err := root.Mkdir(dst, fi.Mode().Perm()); err != nil {
				return err
			}
		case d.Type()&fs.ModeSymlink != 0:
			t, err := root.Readlink(p)
			if err != nil {
				return err
			}
			if err := root.Symlink(t, dst); err != nil {
				return err
			}
		case d.Type().IsRegular():
			src, err := root.Open(p)
			if err != nil {
				return err
			}
			out, err := root.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fi.Mode().Perm())
			if err != nil {
				src.Close()
				return err
			}
			_, err = io.Copy(out, src)
			src.Close()
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		default:
			return nil
		}
		adopt(root, dst)
		return nil
	})
}

func zipTree(ctx context.Context, root *os.Root, rel string, zw *zip.Writer) error {
	base := path.Dir(rel)
	return fs.WalkDir(root.FS(), rel, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := p
		if base != "." {
			name = strings.TrimPrefix(p, base+"/")
		}
		if name == "." {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			h, _ := zip.FileInfoHeader(fi)
			h.Name = name + "/"
			_, err := zw.CreateHeader(h)
			return err
		}
		if !d.Type().IsRegular() {
			return nil // symlinks and devices are not archived
		}
		h, err := zip.FileInfoHeader(fi)
		if err != nil {
			return err
		}
		h.Name, h.Method = name, zip.Deflate
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		f, err := root.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(w, f)
		return err
	})
}

func tarTree(ctx context.Context, root *os.Root, rel string, tw *tar.Writer, hook *tarHooks) error {
	base := path.Dir(rel)
	return fs.WalkDir(root.FS(), rel, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := p
		if base != "." {
			name = strings.TrimPrefix(p, base+"/")
		}
		if name == "." {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		link := ""
		if d.Type()&fs.ModeSymlink != 0 {
			link, _ = root.Readlink(p)
		} else if !d.IsDir() && !d.Type().IsRegular() {
			return nil
		}
		h, err := tar.FileInfoHeader(fi, link)
		if err != nil {
			return err
		}
		h.Name = name
		if d.IsDir() {
			h.Name += "/"
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if d.Type().IsRegular() {
			if hook != nil && hook.file != nil {
				hook.file(name, fi.Size())
			}
			f, err := root.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			var out io.Writer = tw
			if hook != nil && hook.bytes != nil {
				out = &progressWriter{w: tw, add: hook.bytes}
			}
			_, err = copyCtx(ctx, out, f)
			return err
		}
		return nil
	})
}

// extract unpacks a zip or tar(.gz) archive into dst. Entry names are checked
// and every write goes through dst's os.Root, so no entry can land outside it.
// Links and device files are skipped.
func extract(ctx context.Context, root *os.Root, src string, dst *os.Root, budget int64, overwrite bool) (int, error) {
	lower := strings.ToLower(src)
	flags := os.O_CREATE | os.O_WRONLY | os.O_EXCL
	if overwrite {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	var written int64
	count := 0
	put := func(name string, mode fs.FileMode, r io.Reader) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name = path.Clean(strings.TrimPrefix(strings.ReplaceAll(name, `\`, "/"), "/"))
		if !fs.ValidPath(name) || name == "." {
			return bad("arsip berisi path berbahaya: %s", name)
		}
		if err := dst.MkdirAll(path.Dir(name), 0o755); err != nil {
			return err
		}
		f, err := dst.OpenFile(name, flags, mode.Perm()|0o600)
		if err != nil {
			return err
		}
		n, err := io.Copy(f, io.LimitReader(r, budget-written+1))
		written += n
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil && written > budget {
			err = &Error{507, "isi arsip lebih besar dari ruang disk yang tersisa"}
		}
		count++
		return err
	}
	switch {
	case strings.HasSuffix(lower, ".zip"):
		f, err := root.Open(src)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			return 0, err
		}
		zr, err := zip.NewReader(f, fi.Size())
		if err != nil {
			return 0, bad("bukan file zip yang valid")
		}
		for _, zf := range zr.File {
			if zf.FileInfo().IsDir() {
				name := path.Clean(strings.TrimPrefix(zf.Name, "/"))
				if fs.ValidPath(name) && name != "." {
					if err := dst.MkdirAll(name, 0o755); err != nil {
						return count, err
					}
				}
				continue
			}
			if !zf.Mode().IsRegular() {
				continue
			}
			rc, err := zf.Open()
			if err != nil {
				return count, err
			}
			err = put(zf.Name, zf.Mode(), rc)
			rc.Close()
			if err != nil {
				return count, err
			}
		}
	case strings.HasSuffix(lower, ".tar"), strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		f, err := root.Open(src)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		var r io.Reader = f
		if !strings.HasSuffix(lower, ".tar") {
			gz, err := gzip.NewReader(f)
			if err != nil {
				return 0, bad("bukan file gzip yang valid")
			}
			defer gz.Close()
			r = gz
		}
		tr := tar.NewReader(r)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return count, bad("arsip rusak: %v", err)
			}
			switch h.Typeflag {
			case tar.TypeDir:
				name := path.Clean(strings.TrimPrefix(h.Name, "/"))
				if fs.ValidPath(name) && name != "." {
					if err := dst.MkdirAll(name, 0o755); err != nil {
						return count, err
					}
				}
			case tar.TypeReg:
				if err := put(h.Name, fs.FileMode(h.Mode), tr); err != nil {
					return count, err
				}
			}
		}
	default:
		return 0, bad("format arsip yang didukung: .zip, .tar, .tar.gz, .tgz")
	}
	return count, nil
}

const maxViewBytes = 32 << 20

// imageType sniffs head and returns a raster image MIME type, or "".
func imageType(head []byte) string {
	switch ct := http.DetectContentType(head); ct {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return ct
	}
	return ""
}
