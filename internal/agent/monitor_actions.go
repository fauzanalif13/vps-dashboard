package agent

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"time"

	"vpsdash/internal/wire"
)

type monP struct {
	Range   string `json:"range"`
	Lang    string `json:"lang"`
	Storage bool   `json:"storage"`
	// Viewer's timezone (browser): report times render in it. Optional.
	TZName string `json:"tzName"`
	TZOff  int    `json:"tzOff"` // seconds east of UTC
}

func (a *Agent) registerMonitor() {
	a.register(
		// monitor.report: the data behind the Source Monitoring page.
		&Action{Name: "monitor.report", Min: wire.RoleViewer, Timeout: 90 * time.Second,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q monP
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				return a.buildReport(c.Ctx, reportOpt{Range: q.Range, Lang: q.Lang, Storage: q.Storage, Files: c.Role >= wire.RoleOperator, TZName: q.TZName, TZOff: q.TZOff})
			}},
		// monitor.pdf: the same report as a downloadable PDF.
		&Action{Name: "monitor.pdf", Min: wire.RoleViewer, Audit: auditSensitive, Method: http.MethodGet, Stream: true, Timeout: 2 * time.Minute,
			Target: func(p json.RawMessage) string { return field(p, "range") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q monP
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				r, err := a.buildReport(c.Ctx, reportOpt{Range: q.Range, Lang: q.Lang, Storage: true, Files: c.Role >= wire.RoleOperator, TZName: q.TZName, TZOff: q.TZOff})
				if err != nil {
					return nil, err
				}
				b := renderPDF(r)
				name := fmt.Sprintf("source-monitoring-%s-%s.pdf", r.Range, time.Unix(r.Generated, 0).In(r.Loc).Format("20060102-1504"))
				h := c.W.Header()
				h.Set("Content-Type", "application/pdf")
				h.Set("Content-Length", strconv.Itoa(len(b)))
				h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
				h.Set("Cache-Control", "no-store")
				_, _ = c.W.Write(b)
				return nil, nil
			}},
	)
}
