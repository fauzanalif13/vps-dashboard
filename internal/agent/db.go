package agent

import (
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"vpsdash/internal/wire"
)

// Databases are reached with psql and pg_dump inside their own container
// (docker exec, argument lists, no shell). The dashboard keeps no database
// password and needs no network path to the database.

type pgServer struct {
	Name    string `json:"name"`
	Image   string `json:"image"`
	State   string `json:"state"`
	Enabled bool   `json:"enabled"`
	User    string `json:"user"`
	Default string `json:"defaultUser"`
	DB      string `json:"defaultDb"`
	Project string `json:"project"`
}

func (a *Agent) pgServers(ctx context.Context) ([]pgServer, error) {
	list, err := a.listContainers(ctx)
	if err != nil {
		return nil, err
	}
	cfg := a.cfg.get()
	var out []pgServer
	for _, x := range list {
		img := strings.ToLower(x.Image)
		if !strings.Contains(img, "postgres") && !strings.Contains(img, "postgis") && !strings.Contains(img, "timescale") {
			continue
		}
		name := ctrName(x)
		s := pgServer{Name: name, Image: x.Image, State: x.State, Enabled: true, Project: x.Labels["com.docker.compose.project"]}
		var info struct {
			Config struct {
				Env []string `json:"Env"`
			} `json:"Config"`
		}
		if err := a.docker.get(ctx, "/containers/"+x.ID+"/json", nil, &info); err == nil {
			for _, kv := range info.Config.Env {
				if v, ok := strings.CutPrefix(kv, "POSTGRES_USER="); ok {
					s.Default = v
				}
				if v, ok := strings.CutPrefix(kv, "POSTGRES_DB="); ok {
					s.DB = v
				}
			}
		}
		if s.Default == "" {
			s.Default = "postgres"
		}
		if s.DB == "" {
			s.DB = s.Default
		}
		if c, ok := cfg.DBServers[name]; ok {
			s.Enabled, s.User = c.Enabled, c.User
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (a *Agent) pgServer(ctx context.Context, name string) (pgServer, error) {
	list, err := a.pgServers(ctx)
	if err != nil {
		return pgServer{}, err
	}
	for _, s := range list {
		if s.Name == name {
			if !s.Enabled {
				return s, denied("server database %s dinonaktifkan di Pengaturan", name)
			}
			if s.State != "running" {
				return s, conflict("container %s tidak berjalan", name)
			}
			if s.User == "" {
				s.User = s.Default
			}
			return s, nil
		}
	}
	return pgServer{}, notFound("server database %q tidak ditemukan", name)
}

// psql runs SQL and returns the raw CSV output.
func (a *Agent) psql(ctx context.Context, s pgServer, db, sql string, readOnly bool, maxOut int) (string, bool, error) {
	if !dbNameRe.MatchString(db) {
		return "", false, bad("nama database tidak valid")
	}
	cfg := a.cfg.get()
	opts := fmt.Sprintf("-c statement_timeout=%d -c lock_timeout=10000", cfg.QueryTimeout*1000)
	if readOnly {
		opts += " -c default_transaction_read_only=on"
	}
	out := &capWriter{max: maxOut}
	cmd := []string{"psql", "-X", "-v", "ON_ERROR_STOP=1", "--csv", "-P", "null=∅", "-U", s.User, "-d", db, "-c", sql}
	code, stderr, err := a.docker.Exec(ctx, s.Name, cmd, []string{"PGOPTIONS=" + opts, "PGAPPNAME=vpsdash"}, out)
	if err != nil {
		return "", false, err
	}
	if code != 0 {
		msg := strings.TrimSpace(stderr)
		msg = strings.TrimPrefix(msg, "psql:")
		if msg == "" {
			msg = fmt.Sprintf("psql keluar dengan kode %d", code)
		}
		return "", false, &Error{400, strings.TrimSpace(msg)}
	}
	return out.buf.String(), out.cut, nil
}

// table parses psql CSV output. ok is false when it is not one result set.
func parseTable(s string, maxRows int) (cols []string, rows [][]string, more bool, ok bool) {
	r := csv.NewReader(strings.NewReader(s))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	recs, err := r.ReadAll()
	if err != nil || len(recs) == 0 {
		return nil, nil, false, false
	}
	n := len(recs[0])
	for _, rec := range recs[1:] {
		if len(rec) != n {
			return nil, nil, false, false
		}
	}
	rows = recs[1:]
	if len(rows) > maxRows {
		rows, more = rows[:maxRows], true
	}
	return recs[0], rows, more, true
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func (a *Agent) registerDB() {
	type dbP struct {
		Server string `json:"server"`
		DB     string `json:"db"`
		Schema string `json:"schema"`
		Table  string `json:"table"`
		SQL    string `json:"sql"`
		Write  bool   `json:"write"`
		Limit  int    `json:"limit"`
		Offset int    `json:"offset"`
		Format string `json:"format"`
	}
	target := func(p json.RawMessage) string { return field(p, "server", "db", "table") }
	a.register(
		&Action{Name: "db.servers", Min: wire.RoleOperator, Run: func(c *Call, p json.RawMessage) (any, error) {
			list, err := a.pgServers(c.Ctx)
			if list == nil {
				list = []pgServer{}
			}
			return list, err
		}},
		&Action{Name: "db.databases", Min: wire.RoleOperator, Target: target, Run: func(c *Call, p json.RawMessage) (any, error) {
			var q dbP
			if err := decode(p, &q); err != nil {
				return nil, err
			}
			s, err := a.pgServer(c.Ctx, q.Server)
			if err != nil {
				return nil, err
			}
			out, _, err := a.psql(c.Ctx, s, "postgres", `SELECT d.datname, pg_database_size(d.datname), pg_get_userbyid(d.datdba), pg_encoding_to_char(d.encoding), (SELECT count(*) FROM pg_stat_activity a WHERE a.datname = d.datname) FROM pg_database d WHERE NOT d.datistemplate ORDER BY 1`, true, 1<<20)
			if err != nil {
				return nil, err
			}
			_, rows, _, _ := parseTable(out, 10000)
			res := []map[string]any{}
			for _, r := range rows {
				size, _ := strconv.ParseInt(r[1], 10, 64)
				conns, _ := strconv.Atoi(r[4])
				res = append(res, map[string]any{"name": r[0], "size": size, "owner": r[2], "encoding": r[3], "connections": conns})
			}
			return map[string]any{"server": s, "databases": res}, nil
		}},
		&Action{Name: "db.tables", Min: wire.RoleOperator, Target: target, Run: func(c *Call, p json.RawMessage) (any, error) {
			var q dbP
			if err := decode(p, &q); err != nil {
				return nil, err
			}
			s, err := a.pgServer(c.Ctx, q.Server)
			if err != nil {
				return nil, err
			}
			out, _, err := a.psql(c.Ctx, s, q.DB, `SELECT n.nspname, c.relname, c.relkind, GREATEST(c.reltuples, 0)::bigint, pg_total_relation_size(c.oid) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind IN ('r','p','v','m','f') AND n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname NOT LIKE 'pg_toast%' AND n.nspname NOT LIKE 'pg_temp%' ORDER BY 1, 2`, true, 8<<20)
			if err != nil {
				return nil, err
			}
			_, rows, _, _ := parseTable(out, 20000)
			kinds := map[string]string{"r": "tabel", "p": "tabel partisi", "v": "view", "m": "materialized view", "f": "foreign"}
			res := []map[string]any{}
			for _, r := range rows {
				est, _ := strconv.ParseInt(r[3], 10, 64)
				size, _ := strconv.ParseInt(r[4], 10, 64)
				res = append(res, map[string]any{"schema": r[0], "name": r[1], "kind": kinds[r[2]], "rows": est, "size": size})
			}
			return res, nil
		}},
		&Action{Name: "db.rows", Min: wire.RoleOperator, Audit: auditSensitive, Target: target, Run: func(c *Call, p json.RawMessage) (any, error) {
			var q dbP
			if err := decode(p, &q); err != nil {
				return nil, err
			}
			if q.Schema == "" || q.Table == "" || len(q.Schema) > 63 || len(q.Table) > 63 {
				return nil, bad("schema dan tabel wajib diisi")
			}
			if q.Limit <= 0 || q.Limit > 500 {
				q.Limit = 50
			}
			if q.Offset < 0 {
				q.Offset = 0
			}
			s, err := a.pgServer(c.Ctx, q.Server)
			if err != nil {
				return nil, err
			}
			sql := fmt.Sprintf("SELECT * FROM %s.%s LIMIT %d OFFSET %d", quoteIdent(q.Schema), quoteIdent(q.Table), q.Limit+1, q.Offset)
			out, cut, err := a.psql(c.Ctx, s, q.DB, sql, true, 16<<20)
			if err != nil {
				return nil, err
			}
			cols, rows, _, ok := parseTable(out, q.Limit+1)
			if !ok {
				return nil, &Error{500, "hasil tidak bisa dibaca"}
			}
			more := len(rows) > q.Limit
			if more {
				rows = rows[:q.Limit]
			}
			cnt, _, _ := a.psql(c.Ctx, s, q.DB, fmt.Sprintf("SELECT count(*) FROM (SELECT 1 FROM %s.%s LIMIT 1000001) t", quoteIdent(q.Schema), quoteIdent(q.Table)), true, 1024)
			_, cr, _, _ := parseTable(cnt, 1)
			total := int64(-1)
			if len(cr) == 1 {
				total, _ = strconv.ParseInt(cr[0][0], 10, 64)
			}
			return map[string]any{"columns": cols, "rows": rows, "more": more, "truncated": cut, "total": total}, nil
		}},
		&Action{Name: "db.query", Min: wire.RoleOperator, Audit: auditSensitive, Body: 1 << 20, Timeout: 11 * time.Minute,
			Target: func(p json.RawMessage) string {
				t := field(p, "server", "db", "sql")
				if len(t) > 300 {
					t = t[:300] + "…"
				}
				return t
			},
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q dbP
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				if strings.TrimSpace(q.SQL) == "" {
					return nil, bad("query kosong")
				}
				cfg := a.cfg.get()
				if q.Write {
					if c.Role < wire.RoleAdmin {
						return nil, denied("hanya admin yang boleh menjalankan query yang mengubah data")
					}
					if !cfg.AllowDBWrites {
						return nil, denied("query tulis dimatikan. Aktifkan di Pengaturan → Database")
					}
					a.audit.Append(c.Actor, "db.query.write", q.Server+":"+q.DB, c.IP, "begin", q.SQL)
				}
				s, err := a.pgServer(c.Ctx, q.Server)
				if err != nil {
					return nil, err
				}
				start := time.Now()
				out, cut, err := a.psql(c.Ctx, s, q.DB, q.SQL, !q.Write, 32<<20)
				if err != nil {
					return nil, err
				}
				res := map[string]any{"ms": time.Since(start).Milliseconds(), "truncated": cut}
				if cols, rows, more, ok := parseTable(out, cfg.QueryMaxRows); ok && len(cols) > 0 && !(len(cols) == 1 && len(rows) == 0 && isTag(cols[0])) {
					res["columns"], res["rows"], res["more"] = cols, rows, more
				} else {
					if len(out) > 1<<20 {
						out = out[:1<<20]
					}
					res["text"] = out
				}
				return res, nil
			}},
		&Action{Name: "db.dump", Min: wire.RoleAdmin, Audit: auditSensitive, Method: http.MethodGet, Stream: true, Target: target, Timeout: 3 * time.Hour,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q dbP
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				s, err := a.pgServer(c.Ctx, q.Server)
				if err != nil {
					return nil, err
				}
				if !dbNameRe.MatchString(q.DB) {
					return nil, bad("nama database tidak valid")
				}
				ts := time.Now().Format("20060102-150405")
				name := fmt.Sprintf("%s_%s_%s.sql.gz", s.Name, q.DB, ts)
				gz := gzip.NewWriter(c.W)
				sw, err := newSigWriter(gz, a.backups.sigKey)
				if err != nil {
					_ = gz.Close()
					return nil, err
				}
				h := c.W.Header()
				h.Set("Content-Type", "application/gzip")
				h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
				code, stderr, err := a.docker.Exec(c.Ctx, s.Name, []string{"pg_dump", "-U", s.User, "-d", q.DB, "--no-password"}, nil, sw)
				if err != nil {
					return nil, err
				}
				if code != 0 {
					return nil, &Error{500, "pg_dump gagal: " + strings.TrimSpace(stderr)}
				}
				if err := sw.finish(); err != nil {
					return nil, err
				}
				return nil, gz.Close()
			}},
	)
}

func isTag(s string) bool {
	for _, t := range []string{"INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "ALTER", "SET", "BEGIN", "COMMIT", "ROLLBACK", "GRANT", "REVOKE", "TRUNCATE", "VACUUM", "ANALYZE", "COPY"} {
		if strings.HasPrefix(s, t) {
			return true
		}
	}
	return false
}

// pgDumpToProgress streams a signed gzip'd plain dump of db to w, with an
// optional callback for the raw dump bytes produced (before gzip) used by the
// progress bar.
func (a *Agent) pgDumpToProgress(ctx context.Context, server, db string, w io.Writer, onBytes func(int64), sigKey []byte) error {
	s, err := a.pgServer(ctx, server)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(w)
	sw, err := newSigWriter(gz, sigKey)
	if err != nil {
		_ = gz.Close()
		return err
	}
	var out io.Writer = sw
	if onBytes != nil {
		out = &progressWriter{w: sw, add: onBytes}
	}
	code, stderr, err := a.docker.Exec(ctx, s.Name, []string{"pg_dump", "-U", s.User, "-d", db, "--no-password"}, nil, out)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("pg_dump gagal: %s", strings.TrimSpace(stderr))
	}
	if err := sw.finish(); err != nil {
		return err
	}
	return gz.Close()
}

// pgDatabaseSize returns pg_database_size in bytes, best effort.
func (a *Agent) pgDatabaseSize(ctx context.Context, server, db string) (int64, error) {
	s, err := a.pgServer(ctx, server)
	if err != nil {
		return 0, err
	}
	out, _, err := a.psql(ctx, s, "postgres", "SELECT pg_database_size("+sqlQuote(db)+")", true, 1024)
	if err != nil {
		return 0, err
	}
	_, rows, _, _ := parseTable(out, 1)
	if len(rows) == 0 || len(rows[0]) == 0 {
		return 0, nil
	}
	n, err := strconv.ParseInt(rows[0][0], 10, 64)
	if err != nil || n < 0 {
		return 0, err
	}
	return n, nil
}
