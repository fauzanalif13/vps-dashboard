package panel

import (
	"strings"
	"testing"
)

func TestParseFeatures(t *testing.T) {
	all := parseFeatures("")
	for _, id := range append(append([]string{}, coreFeatures...), optionalFeatures...) {
		if !all.has(id) {
			t.Fatalf("kosong harus berarti semua aktif; %s tidak aktif", id)
		}
	}

	core := parseFeatures("core")
	if core.has("notify") || core.has("terminal") || core.has("docker") {
		t.Fatal("core tidak boleh mengaktifkan komponen opsional")
	}
	if !core.has("overview") || !core.has("settings") {
		t.Fatal("menu inti harus selalu aktif")
	}

	sub := parseFeatures("Docker, files, tidak-dikenal")
	if !sub.has("docker") || !sub.has("files") || sub.has("notify") || sub.has("terminal") {
		t.Fatalf("subset salah: %v", sub.list())
	}
	if got := strings.Join(sub.list(), ","); got != "overview,settings,docker,files" {
		t.Fatalf("list = %s", got)
	}
}

func TestFeatureActionAllowed(t *testing.T) {
	s := &Server{feats: parseFeatures("backups,files")}
	if !s.actionAllowed("backups.list") || !s.actionAllowed("files.list") {
		t.Fatal("aksi komponen aktif ditolak")
	}
	if !s.actionAllowed("db.servers") {
		t.Fatal("db dipakai halaman Backup, harus diizinkan saat backups aktif")
	}
	if s.actionAllowed("notify.poll") || s.actionAllowed("clean.scan") || s.actionAllowed("router.usage") {
		t.Fatal("aksi komponen nonaktif diizinkan")
	}
	if !s.actionAllowed("system.overview") {
		t.Fatal("aksi inti harus selalu diizinkan")
	}
}
