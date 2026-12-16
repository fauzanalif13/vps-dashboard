package panel

import (
	"net/http"
	"strings"
)

// Komponen opsional dashboard. Dipilih saat pemasangan lewat VD_FEATURES
// (ditulis .env oleh `vpsdash setup`). Menu yang tidak dipilih tidak
// ditampilkan di sidebar dan endpoint-nya ditolak.
var optionalFeatures = []string{
	"notify", "assistant", "monitor", "docker", "files", "clean", "db",
	"backups", "restore", "terminal", "airouter", "activity", "docs",
}

// Menu inti selalu aktif.
var coreFeatures = []string{"overview", "settings"}

type featureSet struct {
	enabled  map[string]bool
	explicit bool
}

// parseFeatures membaca VD_FEATURES. Nilai kosong (instalasi lama) berarti
// semua komponen aktif; "core"/"none"/"minimal" berarti hanya menu inti;
// "all" berarti semuanya.
func parseFeatures(raw string) featureSet {
	f := featureSet{enabled: map[string]bool{}}
	for _, id := range coreFeatures {
		f.enabled[id] = true
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		for _, id := range optionalFeatures {
			f.enabled[id] = true
		}
		return f
	}
	f.explicit = true
	for _, part := range strings.Split(raw, ",") {
		id := strings.ToLower(strings.TrimSpace(part))
		switch id {
		case "", "core", "none", "minimal":
			// hanya menu inti
		case "all":
			for _, o := range optionalFeatures {
				f.enabled[o] = true
			}
		default:
			for _, o := range optionalFeatures {
				if o == id {
					f.enabled[id] = true
				}
			}
		}
	}
	return f
}

// has melaporkan apakah komponen aktif. featureSet kosong (mis. Server yang
// dibuat langsung di test) berarti semua komponen aktif.
func (f featureSet) has(id string) bool {
	if !f.explicit {
		return true
	}
	return f.enabled[id]
}

// list mengembalikan daftar komponen aktif, menu inti lebih dulu.
func (f featureSet) list() []string {
	out := make([]string, 0, len(coreFeatures)+len(optionalFeatures))
	for _, id := range coreFeatures {
		if f.has(id) {
			out = append(out, id)
		}
	}
	for _, id := range optionalFeatures {
		if f.has(id) {
			out = append(out, id)
		}
	}
	return out
}

// feature menolak endpoint milik komponen yang tidak dipilih saat pemasangan.
func (s *Server) feature(ids []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, id := range ids {
			if s.feats.has(id) {
				next.ServeHTTP(w, r)
				return
			}
		}
		writeErr(w, http.StatusNotFound, "fitur ini tidak diaktifkan saat pemasangan")
	})
}

// actionAllowed memetakan aksi agent ke komponennya. Beberapa aksi dipakai
// bersama halaman lain (mis. backups memakai db.servers dan files.roots), jadi
// aksi tetap diizinkan bila salah satu komponen pemakainya aktif.
func (s *Server) actionAllowed(action string) bool {
	i := strings.IndexByte(action, '.')
	if i <= 0 {
		return true
	}
	switch action[:i] {
	case "notify":
		return s.feats.has("notify")
	case "clean":
		return s.feats.has("clean")
	case "router", "ai":
		return s.feats.has("airouter") || s.feats.has("terminal") || s.feats.has("assistant")
	case "backups":
		return s.feats.has("backups") || s.feats.has("restore")
	case "audit":
		return s.feats.has("activity")
	case "monitor":
		return s.feats.has("monitor")
	case "files":
		return s.feats.has("files") || s.feats.has("backups") || s.feats.has("restore")
	case "db":
		return s.feats.has("db") || s.feats.has("backups") || s.feats.has("restore")
	case "docker":
		return s.feats.has("docker") || s.feats.has("airouter")
	}
	return true
}
