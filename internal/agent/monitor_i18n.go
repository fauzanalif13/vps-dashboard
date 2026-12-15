package agent

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Wording of the monitoring report in both interface languages. The report is
// written on the server (the PDF and the insight sentences), so it carries its
// own small dictionary; the browser's dictionary only covers the page chrome.
type msg struct{ ID, EN string }

var monMsg = map[string]msg{
	// document
	"title":     {"Laporan Source Monitoring", "Source Monitoring Report"},
	"subtitle":  {"Ringkasan pemakaian resource VPS", "VPS resource usage summary"},
	"server":    {"Server", "Server"},
	"period":    {"Periode", "Period"},
	"range":     {"Rentang", "Range"},
	"generated": {"Dibuat", "Generated"},
	"coverage":  {"Data terkumpul", "Data collected"},
	"coverageV": {"%s dari rentang (%d titik data)", "%s of the range (%d data points)"},
	"nodata":    {"Belum ada data pemantauan pada rentang ini. Pemantau mulai mencatat sejak agent berjalan; coba lagi beberapa menit lagi.", "No monitoring data in this range yet. Recording starts when the agent runs; try again in a few minutes."},
	"r1h":       {"1 jam terakhir", "Last 1 hour"},
	"r6h":       {"6 jam terakhir", "Last 6 hours"},
	"r1d":       {"1 hari terakhir", "Last 1 day"},
	"r7d":       {"7 hari terakhir", "Last 7 days"},
	"r30d":      {"30 hari terakhir", "Last 30 days"},
	"page":      {"Halaman %d dari %d", "Page %d of %d"},

	// sections
	"s_summary":  {"1. Ringkasan & insight", "1. Summary & insights"},
	"s_host":     {"2. Profil server", "2. Server profile"},
	"s_resource": {"3. Pemakaian resource host", "3. Host resource usage"},
	"s_memory":   {"4. Memori: siapa yang memakai", "4. Memory: who is using it"},
	"s_cpu":      {"5. CPU: siapa yang memakai", "5. CPU: who is using it"},
	"s_storage":  {"6. Penyimpanan", "6. Storage"},
	"s_events":   {"7. Aktivitas container", "7. Container activity"},
	"s_procs":    {"8. Proses terbesar saat ini", "8. Largest processes right now"},
	"s_notes":    {"9. Catatan metode", "9. Method notes"},

	"lvl_crit": {"KRITIS", "CRITICAL"},
	"lvl_warn": {"PERHATIAN", "WARNING"},
	"lvl_info": {"INFO", "INFO"},
	"lvl_ok":   {"BAIK", "GOOD"},

	// host profile
	"h_name":   {"Hostname", "Hostname"},
	"h_os":     {"Sistem operasi", "Operating system"},
	"h_kernel": {"Kernel", "Kernel"},
	"h_cpu":    {"CPU", "CPU"},
	"h_mem":    {"Memori (RAM)", "Memory (RAM)"},
	"h_swap":   {"Swap", "Swap"},
	"h_uptime": {"Uptime", "Uptime"},
	"h_zone":   {"Zona waktu", "Time zone"},
	"cores":    {"%d vCPU", "%d vCPU"},

	// resource table
	"c_metric": {"Metrik", "Metric"},
	"c_avg":    {"Rata-rata", "Average"},
	"c_p95":    {"P95", "P95"},
	"c_peak":   {"Puncak", "Peak"},
	"c_peakat": {"Waktu puncak", "Peak time"},
	"m_cpu":    {"CPU total", "CPU total"},
	"m_mem":    {"Memori terpakai", "Memory used"},
	"m_load":   {"Load 1 menit", "Load (1 min)"},
	"m_iowait": {"I/O wait", "I/O wait"},
	"m_steal":  {"Steal (hypervisor)", "Steal (hypervisor)"},
	"m_rx":     {"Jaringan masuk", "Network in"},
	"m_tx":     {"Jaringan keluar", "Network out"},
	"m_diskR":  {"Disk baca", "Disk read"},
	"m_diskW":  {"Disk tulis", "Disk write"},
	"ch_cpu":   {"CPU, memori & load (%)", "CPU, memory & load (%)"},
	"ch_net":   {"Jaringan (per detik)", "Network (per second)"},
	"ch_io":    {"Disk I/O (per detik)", "Disk I/O (per second)"},
	"lg_cpu":   {"CPU", "CPU"},
	"lg_mem":   {"Memori", "Memory"},
	"lg_load":  {"Load per core", "Load per core"},
	"lg_in":    {"Masuk", "In"},
	"lg_out":   {"Keluar", "Out"},
	"lg_read":  {"Baca", "Read"},
	"lg_write": {"Tulis", "Write"},
	"totals":   {"Total perkiraan dalam rentang: jaringan masuk %s, keluar %s; disk dibaca %s, ditulis %s.", "Estimated totals in the range: network in %s, out %s; disk read %s, written %s."},
	"swapline": {"Swap: rata-rata %s, tertinggi %s dari %s.", "Swap: average %s, highest %s of %s."},

	// memory / cpu
	"mem_intro": {"Memori host rata-rata %s dari %s. Tabel berikut mengurutkan container menurut pemakaian memori rata-rata.", "Host memory averaged %s of %s. The table ranks containers by average memory use."},
	"cpu_intro": {"CPU host rata-rata %s dengan %d vCPU. Tabel berikut mengurutkan container menurut pemakaian CPU rata-rata (100%% = satu core penuh).", "Host CPU averaged %s across %d vCPU. The table ranks containers by average CPU use (100%% = one full core)."},
	"t_ctr":     {"Container", "Container"},
	"t_memavg":  {"Mem rata-rata", "Avg memory"},
	"t_mempeak": {"Mem puncak", "Peak memory"},
	"t_share":   {"% RAM", "% of RAM"},
	"t_limit":   {"Batas", "Limit"},
	"t_cpuavg":  {"CPU rata-rata", "Avg CPU"},
	"t_cpupeak": {"CPU puncak", "Peak CPU"},
	"t_seen":    {"Terlihat", "Seen"},
	"t_state":   {"Status", "Status"},
	"outside":   {"Di luar container (sistem, proses host, cache): rata-rata %s.", "Outside containers (system, host processes, cache): average %s."},
	"noctr":     {"Tidak ada data container pada rentang ini.", "No container data in this range."},
	"stopped":   {"Container tidak berjalan pada rentang ini", "Containers not running in this range"},

	// storage
	"disk_t":     {"Pemakaian disk per filesystem", "Disk use per file system"},
	"t_mount":    {"Mount", "Mount"},
	"t_used":     {"Terpakai", "Used"},
	"t_free":     {"Sisa", "Free"},
	"t_total":    {"Total", "Total"},
	"t_growth":   {"Perubahan", "Change"},
	"t_perday":   {"Per hari", "Per day"},
	"t_full":     {"Penuh dalam", "Full in"},
	"d_days":     {"%.0f hari", "%.0f days"},
	"d_over":     {"> 1 tahun", "> 1 year"},
	"na":         {"–", "–"},
	"docker_t":   {"Pemakaian Docker", "Docker usage"},
	"t_kind":     {"Jenis", "Kind"},
	"t_size":     {"Ukuran", "Size"},
	"t_reclaim":  {"Bisa dibersihkan", "Reclaimable"},
	"t_count":    {"Jumlah", "Count"},
	"k_images":   {"Image", "Images"},
	"k_ctrs":     {"Lapisan tulis container", "Container write layers"},
	"k_vols":     {"Volume", "Volumes"},
	"k_build":    {"Cache build", "Build cache"},
	"top_vols":   {"Volume terbesar", "Largest volumes"},
	"top_images": {"Image terbesar", "Largest images"},
	"top_dirs":   {"Folder terbesar di host", "Largest folders on the host"},
	"top_files":  {"Berkas terbesar di home", "Largest files in home"},
	"t_name":     {"Nama", "Name"},
	"t_usedby":   {"Dipakai oleh", "Used by"},
	"t_path":     {"Lokasi", "Path"},
	"unused":     {"tidak dipakai", "unused"},
	"truncated":  {"Pemindaian dibatasi waktu; angka folder bisa lebih kecil dari kenyataan.", "The scan is time-limited; folder sizes may be underestimated."},
	"nostorage":  {"Pemindaian penyimpanan tidak tersedia.", "Storage scan unavailable."},
	"stnote":     {"Ukuran image Docker menghitung layer bersama berkali-kali, sehingga total bisa lebih besar dari pemakaian disk nyata.", "Docker image sizes count shared layers more than once, so the total can exceed real disk use."},

	// events
	"ev_intro":      {"Perubahan status container yang tercatat pada rentang ini (terbaru di atas).", "Container state changes recorded in this range (newest first)."},
	"ev_none":       {"Tidak ada perubahan status container pada rentang ini.", "No container state changes in this range."},
	"t_time":        {"Waktu", "Time"},
	"t_event":       {"Kejadian", "Event"},
	"t_detail":      {"Detail", "Detail"},
	"ev_new":        {"container baru", "new container"},
	"ev_gone":       {"container hilang", "container removed"},
	"ev_recreated":  {"dibuat ulang", "recreated"},
	"ev_started":    {"dijalankan", "started"},
	"ev_stopped":    {"berhenti", "stopped"},
	"ev_unhealthy":  {"tidak sehat", "became unhealthy"},
	"ev_restarting": {"restart berulang", "restarting"},
	"ev_more":       {"… dan %d kejadian lain (tidak ditampilkan).", "… and %d more events (not shown)."},

	// processes
	"p_intro": {"Proses dengan memori resident (RSS) terbesar saat laporan dibuat. Kolom container terisi bila proses berjalan di dalam container.", "Processes with the largest resident memory (RSS) at the time of the report. The container column is filled when the process runs inside a container."},
	"t_pid":   {"PID", "PID"},
	"t_proc":  {"Proses", "Process"},
	"t_user":  {"Pengguna", "User"},
	"t_rss":   {"Memori (RSS)", "Memory (RSS)"},
	"p_none":  {"Daftar proses tidak dapat dibaca.", "The process list could not be read."},

	// notes
	"n_1": {"Sumber data: agent dashboard membaca /proc host setiap 5 detik, merata-ratakan per menit, lalu menyimpan satu catatan per menit selama 24 jam terakhir dan rata-rata 5 menit selama 30 hari (file monitor.jsonl di volume agent).", "Data source: the dashboard agent reads the host /proc every 5 seconds, averages it per minute, and keeps one record per minute for the last 24 hours and 5-minute averages for 30 days (monitor.jsonl in the agent volume)."},
	"n_2": {"Statistik container berasal dari Docker stats. Memori container tidak menghitung cache file yang tidak aktif. Persentase RAM dihitung terhadap total RAM host.", "Container figures come from Docker stats. Container memory excludes inactive file cache. RAM percentages are relative to total host RAM."},
	"n_3": {"Nilai puncak CPU diambil dari pembacaan 5 detik tertinggi dalam satu menit. Total jaringan dan disk adalah perkiraan dari laju rata-rata, bukan hitungan byte persis.", "Peak CPU is the highest 5-second reading within a minute. Network and disk totals are estimates from average rates, not exact byte counts."},
	"n_4": {"Jika agent pernah mati atau di-restart, ada celah pada data; persentase cakupan di halaman pertama menunjukkan seberapa lengkap rentang yang diminta.", "If the agent was stopped or restarted there are gaps in the data; the coverage figure on the first page shows how complete the requested range is."},
	"n_5": {"Pemindaian penyimpanan adalah kondisi saat laporan dibuat (di-cache hingga 10 menit), bukan riwayat.", "The storage scan is a snapshot taken when the report was made (cached for up to 10 minutes), not a history."},

	// insights: titles and texts
	"i_nodata_t": {"Belum ada data", "No data yet"},
	"i_cov_t":    {"Cakupan data terbatas", "Limited data coverage"},
	"i_cov":      {"Pemantauan baru merekam %s dari rentang yang diminta, jadi angka di laporan ini hanya mewakili periode tersebut.", "Monitoring has recorded only %s of the requested range, so the figures here represent just that period."},

	"i_mem_crit_t": {"Memori hampir penuh", "Memory nearly full"},
	"i_mem_warn_t": {"Memori tinggi", "High memory"},
	"i_mem_ok_t":   {"Memori aman", "Memory is healthy"},
	"i_mem":        {"Pemakaian memori host rata-rata %s (P95 %s), puncak %s pada %s. %s dari sampel berada di atas 85%%.", "Host memory averaged %s (P95 %s), peaking at %s on %s. %s of samples were above 85%%."},
	"i_mem_top":    {"Pemakai memori terbesar: %s.", "Largest memory users: %s."},
	"i_mem_out":    {"Sekitar %s memori terpakai di luar container (sistem dan proses host).", "About %s of memory is used outside containers (system and host processes)."},
	"i_limit_t":    {"Container mendekati batas memori", "Container close to its memory limit"},
	"i_limit":      {"%s mencapai %s dari batas %s (%s). Jika melewatinya, container bisa di-kill (OOM).", "%s reached %s of its %s limit (%s). Beyond it the container can be OOM-killed."},
	"i_swap_t":     {"Swap dipakai", "Swap in use"},
	"i_swap":       {"Swap terpakai rata-rata %s dan tertinggi %s dari %s. Memori fisik kemungkinan kurang pada beberapa waktu.", "Swap averaged %s and peaked at %s of %s. Physical memory was likely short at times."},

	"i_cpu_warn_t": {"CPU sering tinggi", "CPU often high"},
	"i_cpu_ok_t":   {"CPU aman", "CPU is healthy"},
	"i_cpu":        {"CPU host rata-rata %s (P95 %s), puncak %s pada %s. %s dari sampel berada di atas 80%%.", "Host CPU averaged %s (P95 %s), peaking at %s on %s. %s of samples were above 80%%."},
	"i_cpu_top":    {"Pemakai CPU terbesar: %s.", "Largest CPU users: %s."},
	"i_load_t":     {"Load melebihi jumlah core", "Load above core count"},
	"i_load":       {"Load rata-rata %.2f dengan %d vCPU (puncak %.2f). Antrean proses lebih panjang daripada kapasitas CPU.", "Load averaged %.2f on %d vCPU (peak %.2f). The run queue was longer than CPU capacity."},
	"i_iowait_t":   {"Disk menjadi penghambat", "Disk is a bottleneck"},
	"i_iowait":     {"I/O wait rata-rata %s (puncak %s). CPU banyak menunggu disk; periksa proses yang menulis/membaca berat.", "I/O wait averaged %s (peak %s). The CPU spent time waiting on disk; look for heavy readers/writers."},
	"i_steal_t":    {"CPU dicuri hypervisor", "CPU stolen by hypervisor"},
	"i_steal":      {"Steal rata-rata %s (puncak %s). Penyedia VPS membatasi CPU Anda pada waktu tertentu.", "Steal averaged %s (peak %s). The VPS provider throttled your CPU at times."},

	"i_disk_crit_t": {"Disk hampir penuh", "Disk nearly full"},
	"i_disk_warn_t": {"Disk mulai penuh", "Disk filling up"},
	"i_disk_ok_t":   {"Disk aman", "Disk is healthy"},
	"i_disk":        {"%s terpakai %s (%s dari %s), sisa %s.", "%s is %s used (%s of %s), %s free."},
	"i_disk_grow":   {"Pada rentang ini pemakaian berubah %s (%s per hari).", "Over this range use changed by %s (%s per day)."},
	"i_disk_full":   {"Pada laju ini ruang kosong habis dalam sekitar %s.", "At this rate the free space runs out in about %s."},
	"i_disk_okline": {"Semua filesystem di bawah 80%% terpakai.", "All file systems are below 80%% used."},

	"i_store_t":   {"Pemakai storage terbesar", "Largest storage consumers"},
	"i_store":     {"Yang paling banyak memakai ruang: %s.", "Biggest space users: %s."},
	"i_reclaim_t": {"Ruang yang bisa dibebaskan", "Space you can reclaim"},
	"i_reclaim":   {"Sekitar %s bisa dibersihkan dengan aman: %s. Gunakan menu Cleaning.", "About %s can be reclaimed safely: %s. Use the Cleaning menu."},
	"i_unusedvol": {"Volume yang tidak dipakai container mana pun (%s) bisa berisi data; periksa dulu sebelum dihapus.", "Volumes not used by any container (%s) may hold data; check before deleting."},

	"i_ev_t":    {"Container tidak stabil", "Unstable containers"},
	"i_ev":      {"%d kejadian status pada rentang ini. Paling sering: %s.", "%d state changes in this range. Most frequent: %s."},
	"i_down_t":  {"Container tidak sehat atau berhenti", "Container unhealthy or stopped"},
	"i_down":    {"Saat ini bermasalah: %s.", "Currently having problems: %s."},
	"i_net_t":   {"Lalu lintas jaringan", "Network traffic"},
	"i_net":     {"Perkiraan %s masuk dan %s keluar; puncak masuk %s, puncak keluar %s.", "About %s in and %s out; peak in %s, peak out %s."},
	"i_io_t":    {"Aktivitas disk", "Disk activity"},
	"i_io":      {"Perkiraan %s dibaca dan %s ditulis; puncak baca %s, puncak tulis %s.", "About %s read and %s written; peak read %s, peak write %s."},
	"i_allok_t": {"Tidak ada masalah yang menonjol", "Nothing stands out"},
	"i_allok":   {"CPU, memori, dan disk berada dalam batas wajar pada rentang ini.", "CPU, memory and disk stayed within normal limits in this range."},
}

// L looks up a message in the given language and formats it.
func L(lang, key string, a ...any) string {
	m, ok := monMsg[key]
	if !ok {
		return key
	}
	s := m.ID
	if lang == "en" {
		s = m.EN
	}
	if len(a) == 0 {
		return strings.ReplaceAll(s, "%%", "%")
	}
	return fmt.Sprintf(s, a...)
}

var idMonths = [...]string{"Jan", "Feb", "Mar", "Apr", "Mei", "Jun", "Jul", "Agu", "Sep", "Okt", "Nov", "Des"}
var enMonths = [...]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}

// locOrLocal returns the viewer's location, or the server's when unset.
func locOrLocal(loc *time.Location) *time.Location {
	if loc == nil {
		return time.Local
	}
	return loc
}

func fmtTime(lang string, unix int64, loc *time.Location) string {
	if unix == 0 {
		return "–"
	}
	t := time.Unix(unix, 0).In(locOrLocal(loc))
	if lang == "en" {
		return fmt.Sprintf("%s %d, %d %02d:%02d", enMonths[t.Month()-1], t.Day(), t.Year(), t.Hour(), t.Minute())
	}
	return fmt.Sprintf("%d %s %d %02d:%02d", t.Day(), idMonths[t.Month()-1], t.Year(), t.Hour(), t.Minute())
}

func fmtDay(lang string, unix int64, loc *time.Location) string {
	t := time.Unix(unix, 0).In(locOrLocal(loc))
	if lang == "en" {
		return fmt.Sprintf("%s %d", enMonths[t.Month()-1], t.Day())
	}
	return fmt.Sprintf("%d %s", t.Day(), idMonths[t.Month()-1])
}

func fmtBytes(n float64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	var s string
	if n < 1024 {
		s = fmt.Sprintf("%.0f B", n)
	} else {
		u := []string{"KB", "MB", "GB", "TB"}
		i := -1
		for {
			n /= 1024
			i++
			if n < 1024 || i == len(u)-1 {
				break
			}
		}
		if n >= 100 {
			s = fmt.Sprintf("%.0f %s", n, u[i])
		} else {
			s = fmt.Sprintf("%.1f %s", n, u[i])
		}
	}
	if neg {
		return "-" + s
	}
	return s
}

func fmtRate(n float64) string { return fmtBytes(n) + "/s" }

func fmtPct(p float64) string {
	if p < 10 {
		return fmt.Sprintf("%.1f%%", p)
	}
	return fmt.Sprintf("%.0f%%", p)
}

func fmtSigned(n float64) string {
	if n > 0 {
		return "+" + fmtBytes(n)
	}
	return fmtBytes(n)
}

func fmtDuration(lang string, sec int64) string {
	d, h, m := sec/86400, sec%86400/3600, sec%3600/60
	if lang == "en" {
		switch {
		case d > 0:
			return fmt.Sprintf("%dd %dh", d, h)
		case h > 0:
			return fmt.Sprintf("%dh %dm", h, m)
		}
		return fmt.Sprintf("%dm", m)
	}
	switch {
	case d > 0:
		return fmt.Sprintf("%d hr %d j", d, h)
	case h > 0:
		return fmt.Sprintf("%d j %d m", h, m)
	}
	return fmt.Sprintf("%d m", m)
}

func fmtDays(lang string, days float64) string {
	if days > 365 {
		return L(lang, "d_over")
	}
	if days < 1 {
		return fmtDuration(lang, int64(days*86400))
	}
	return L(lang, "d_days", math.Round(days))
}
