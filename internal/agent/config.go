package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Root is a host folder the file manager may open.
type Root struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	ReadOnly bool   `json:"readOnly"`
}

// DBServer holds the settings of one database container.
type DBServer struct {
	Enabled bool   `json:"enabled"`
	User    string `json:"user"` // empty: POSTGRES_USER of the container
}

// BackupJob is one scheduled or manual backup.
type BackupJob struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"` // postgres | files | full
	Server   string `json:"server,omitempty"`
	Database string `json:"database,omitempty"`
	Root     string `json:"root,omitempty"`
	Path     string `json:"path,omitempty"`
	Schedule string `json:"schedule"` // off | daily | weekly
	Time     string `json:"time"`     // HH:MM, server time zone
	Weekday  int    `json:"weekday"`  // 0 = Sunday, for weekly
	Keep     int    `json:"keep"`
}

// Config is everything the agent enforces. It is changed only through the
// settings.save action, which is admin only and audited.
type Config struct {
	ServerName     string              `json:"serverName"`
	Roots          []Root              `json:"roots"`
	ShowHidden     bool                `json:"showHidden"`
	MaxEditBytes   int64               `json:"maxEditBytes"`
	MaxUploadBytes int64               `json:"maxUploadBytes"`
	Protected      []string            `json:"protected"`
	LogTail        int                 `json:"logTail"`
	DBServers      map[string]DBServer `json:"dbServers"`
	QueryTimeout   int                 `json:"queryTimeoutSec"`
	QueryMaxRows   int                 `json:"queryMaxRows"`
	AllowDBWrites  bool                `json:"allowDbWrites"`
	BackupDir      string              `json:"backupDir"`
	MinFreeBytes   int64               `json:"minFreeBytes"`
	Jobs           []BackupJob         `json:"jobs"`
}

func defaultConfig() Config {
	home := strings.TrimRight(os.Getenv("VD_HOME_DIR"), "/")
	if home == "" {
		home = "/home"
	}
	backup := os.Getenv("VD_BACKUP_DIR")
	if backup == "" {
		backup = path.Join(home, "backups", "vpsdash")
	}
	var protected []string
	for _, p := range strings.Split(os.Getenv("VD_PROTECTED"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			protected = append(protected, p)
		}
	}
	return Config{
		ServerName: "VPS",
		Roots: []Root{
			{ID: "home", Name: "Home", Path: home},
			{ID: "volumes", Name: "Docker volumes", Path: "/var/lib/docker/volumes", ReadOnly: true},
			{ID: "letsencrypt", Name: "Sertifikat", Path: "/etc/letsencrypt", ReadOnly: true},
		},
		MaxEditBytes:   2 << 20,
		MaxUploadBytes: 2 << 30,
		Protected:      protected,
		LogTail:        300,
		DBServers:      map[string]DBServer{},
		QueryTimeout:   30,
		QueryMaxRows:   1000,
		BackupDir:      backup,
		MinFreeBytes:   2 << 30,
	}
}

var (
	idRe      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	timeRe    = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
	ctrNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	dbNameRe  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,62}$`)
)

// forbiddenRoot reports host paths the file manager must never open.
func forbiddenRoot(p string) bool {
	for _, f := range []string{"/proc", "/sys", "/dev", "/run"} {
		if p == f || strings.HasPrefix(p, f+"/") {
			return true
		}
	}
	return false
}

func cleanHostPath(p string) (string, error) {
	if !strings.HasPrefix(p, "/") {
		return "", errors.New("path harus absolut (diawali /)")
	}
	c := path.Clean(p)
	if c != strings.TrimSuffix(p, "/") && p != "/" {
		return "", errors.New("path tidak boleh berisi .. atau //")
	}
	return c, nil
}

// validate checks a whole config and fills defaults for empty numbers.
func (c *Config) validate() error {
	c.ServerName = strings.TrimSpace(c.ServerName)
	if c.ServerName == "" || len(c.ServerName) > 40 {
		return errors.New("nama server wajib diisi (maks. 40 karakter)")
	}
	seen := map[string]bool{}
	for i := range c.Roots {
		r := &c.Roots[i]
		r.Name = strings.TrimSpace(r.Name)
		if !idRe.MatchString(r.ID) || seen[r.ID] {
			return fmt.Errorf("ID folder %q tidak valid atau ganda (huruf kecil, angka, - _)", r.ID)
		}
		seen[r.ID] = true
		if r.Name == "" || len(r.Name) > 40 {
			return fmt.Errorf("nama folder %q wajib diisi", r.ID)
		}
		p, err := cleanHostPath(r.Path)
		if err != nil {
			return fmt.Errorf("folder %s: %v", r.Name, err)
		}
		if forbiddenRoot(p) {
			return fmt.Errorf("folder %s: %s tidak boleh dibuka", r.Name, p)
		}
		if p == "/" && !r.ReadOnly {
			return errors.New("folder / hanya boleh baca-saja")
		}
		r.Path = p
	}
	if c.MaxEditBytes < 64<<10 || c.MaxEditBytes > 32<<20 {
		return errors.New("batas edit file harus antara 64 KB dan 32 MB")
	}
	if c.MaxUploadBytes < 1<<20 || c.MaxUploadBytes > 64<<30 {
		return errors.New("batas upload harus antara 1 MB dan 64 GB")
	}
	for _, p := range c.Protected {
		if !ctrNameRe.MatchString(p) {
			return fmt.Errorf("nama container %q tidak valid", p)
		}
	}
	if c.LogTail < 50 || c.LogTail > 10000 {
		return errors.New("jumlah baris log harus antara 50 dan 10000")
	}
	if c.DBServers == nil {
		c.DBServers = map[string]DBServer{}
	}
	for name, s := range c.DBServers {
		if !ctrNameRe.MatchString(name) {
			return fmt.Errorf("server database %q tidak valid", name)
		}
		if s.User != "" && !dbNameRe.MatchString(s.User) {
			return fmt.Errorf("user database %q tidak valid", s.User)
		}
	}
	if c.QueryTimeout < 1 || c.QueryTimeout > 600 {
		return errors.New("batas waktu query harus 1–600 detik")
	}
	if c.QueryMaxRows < 10 || c.QueryMaxRows > 50000 {
		return errors.New("batas baris hasil query harus 10–50000")
	}
	bd, err := cleanHostPath(c.BackupDir)
	if err != nil || bd == "/" || forbiddenRoot(bd) {
		return errors.New("folder backup tidak valid")
	}
	c.BackupDir = bd
	if c.MinFreeBytes < 0 {
		return errors.New("sisa ruang minimum tidak valid")
	}
	jobs := map[string]bool{}
	for i := range c.Jobs {
		if err := c.validateJob(&c.Jobs[i]); err != nil {
			return err
		}
		if jobs[c.Jobs[i].ID] {
			return fmt.Errorf("ID backup %q ganda", c.Jobs[i].ID)
		}
		jobs[c.Jobs[i].ID] = true
	}
	return nil
}

func (c *Config) validateJob(j *BackupJob) error {
	j.Name = strings.TrimSpace(j.Name)
	if !idRe.MatchString(j.ID) {
		return fmt.Errorf("ID backup %q tidak valid", j.ID)
	}
	if j.Name == "" || len(j.Name) > 60 {
		return errors.New("nama backup wajib diisi")
	}
	switch j.Kind {
	case "postgres":
		if !ctrNameRe.MatchString(j.Server) || !dbNameRe.MatchString(j.Database) {
			return fmt.Errorf("backup %s: server dan database wajib dipilih", j.Name)
		}
		j.Root, j.Path = "", ""
	case "files":
		if c.root(j.Root) == nil {
			return fmt.Errorf("backup %s: folder %q tidak ada di daftar folder", j.Name, j.Root)
		}
		if _, err := relPath(j.Path); err != nil {
			return fmt.Errorf("backup %s: %v", j.Name, err)
		}
		j.Server, j.Database = "", ""
	case "full":
		j.Server, j.Database, j.Root, j.Path = "", "", "", ""
	default:
		return fmt.Errorf("backup %s: jenis harus postgres, files atau full", j.Name)
	}
	switch j.Schedule {
	case "off":
	case "daily", "weekly":
		if !timeRe.MatchString(j.Time) {
			return fmt.Errorf("backup %s: jam harus HH:MM", j.Name)
		}
		if j.Weekday < 0 || j.Weekday > 6 {
			return fmt.Errorf("backup %s: hari tidak valid", j.Name)
		}
	default:
		return fmt.Errorf("backup %s: jadwal harus off, daily atau weekly", j.Name)
	}
	if j.Keep < 1 || j.Keep > 365 {
		return fmt.Errorf("backup %s: jumlah disimpan harus 1–365", j.Name)
	}
	return nil
}

func (c Config) root(id string) *Root {
	for i := range c.Roots {
		if c.Roots[i].ID == id {
			return &c.Roots[i]
		}
	}
	return nil
}

func (c Config) isProtected(name string) bool {
	for _, p := range c.Protected {
		if p == name {
			return true
		}
	}
	return false
}

// relPath cleans a path relative to a root. "" and "." mean the root itself.
func relPath(p string) (string, error) {
	p = strings.TrimPrefix(p, "/")
	if p == "" || p == "." {
		return ".", nil
	}
	if strings.ContainsRune(p, 0) || len(p) > 4096 {
		return "", errors.New("path tidak valid")
	}
	c := path.Clean(p)
	if !filepath.IsLocal(c) {
		return "", errors.New("path keluar dari folder")
	}
	return c, nil
}

type configStore struct {
	mu   sync.RWMutex
	upd  sync.Mutex // serialises update so two saves never lose each other's change
	path string
	c    Config
}

func loadConfig(dir string) (*configStore, error) {
	s := &configStore{path: filepath.Join(dir, "config.json"), c: defaultConfig()}
	b, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return s, s.save(s.c)
	}
	if err != nil {
		return nil, err
	}
	c := defaultConfig()
	c.Roots, c.Protected, c.Jobs = nil, nil, nil
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("config.json: %w", err)
	}
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("config.json: %w", err)
	}
	s.c = c
	return s, nil
}

func (s *configStore) get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.c
	// Copies, and never nil: the UI receives [] rather than null.
	c.Roots = append(make([]Root, 0, len(s.c.Roots)), s.c.Roots...)
	c.Protected = append(make([]string, 0, len(s.c.Protected)), s.c.Protected...)
	c.Jobs = append(make([]BackupJob, 0, len(s.c.Jobs)), s.c.Jobs...)
	c.DBServers = make(map[string]DBServer, len(s.c.DBServers))
	for k, v := range s.c.DBServers {
		c.DBServers[k] = v
	}
	return c
}

func (s *configStore) save(c Config) error {
	if err := c.validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.mu.Lock()
	s.c = c
	s.mu.Unlock()
	return nil
}

// update changes the config under the lock and saves it.
func (s *configStore) update(fn func(c *Config) error) error {
	s.upd.Lock()
	defer s.upd.Unlock()
	c := s.get()
	if err := fn(&c); err != nil {
		return err
	}
	return s.save(c)
}
