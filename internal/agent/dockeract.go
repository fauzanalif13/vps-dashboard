package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpsdash/internal/wire"
)

type ctrStat struct {
	CPU      float64 `json:"cpu"`
	Mem      uint64  `json:"mem"`
	MemLimit uint64  `json:"memLimit"`
	at       time.Time
}

// ctrLimit is what the container was configured to use, from inspect.
type ctrLimit struct {
	Mem uint64
	CPU float64
	at  time.Time
}

type statCache struct {
	mu      sync.Mutex
	m       map[string]ctrStat
	limits  map[string]ctrLimit
	running bool
	last    time.Time
}

var stats = &statCache{m: map[string]ctrStat{}, limits: map[string]ctrLimit{}}

type apiContainer struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	ImageID string            `json:"ImageID"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Created int64             `json:"Created"`
	Labels  map[string]string `json:"Labels"`
	Ports   []struct {
		IP          string `json:"IP"`
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
}

func ctrName(c apiContainer) string {
	if len(c.Names) > 0 {
		return strings.TrimPrefix(c.Names[0], "/")
	}
	return c.ID[:12]
}

func (a *Agent) refreshStats(ids []string) {
	stats.mu.Lock()
	if stats.running {
		stats.mu.Unlock()
		return
	}
	stats.running = true
	stats.mu.Unlock()
	defer func() {
		stats.mu.Lock()
		stats.running = false
		stats.last = time.Now()
		stats.mu.Unlock()
	}()
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		sem <- struct{}{}
		go func(id string) {
			defer wg.Done()
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			stats.mu.Lock()
			lim, ok := stats.limits[id]
			stats.mu.Unlock()
			if !ok || time.Since(lim.at) > 10*time.Minute {
				var x struct {
					HostConfig struct {
						Memory   int64 `json:"Memory"`
						NanoCpus int64 `json:"NanoCpus"`
					} `json:"HostConfig"`
				}
				if err := a.docker.get(ctx, "/containers/"+id+"/json", nil, &x); err == nil {
					stats.mu.Lock()
					stats.limits[id] = ctrLimit{Mem: uint64(x.HostConfig.Memory), CPU: float64(x.HostConfig.NanoCpus) / 1e9, at: time.Now()}
					stats.mu.Unlock()
				}
			}
			var s struct {
				CPU struct {
					Usage struct {
						Total uint64 `json:"total_usage"`
					} `json:"cpu_usage"`
					System uint64 `json:"system_cpu_usage"`
					Online int    `json:"online_cpus"`
				} `json:"cpu_stats"`
				Pre struct {
					Usage struct {
						Total uint64 `json:"total_usage"`
					} `json:"cpu_usage"`
					System uint64 `json:"system_cpu_usage"`
				} `json:"precpu_stats"`
				Mem struct {
					Usage uint64            `json:"usage"`
					Limit uint64            `json:"limit"`
					Stats map[string]uint64 `json:"stats"`
				} `json:"memory_stats"`
			}
			if err := a.docker.get(ctx, "/containers/"+id+"/stats", url.Values{"stream": {"false"}}, &s); err != nil {
				return
			}
			st := ctrStat{at: time.Now(), MemLimit: s.Mem.Limit}
			st.Mem = s.Mem.Usage
			if inact, ok := s.Mem.Stats["inactive_file"]; ok && inact < st.Mem {
				st.Mem -= inact
			}
			cd := float64(s.CPU.Usage.Total) - float64(s.Pre.Usage.Total)
			sd := float64(s.CPU.System) - float64(s.Pre.System)
			if sd > 0 && cd > 0 {
				n := s.CPU.Online
				if n == 0 {
					n = 1
				}
				st.CPU = cd / sd * float64(n) * 100
			}
			stats.mu.Lock()
			stats.m[id] = st
			stats.mu.Unlock()
		}(id)
	}
	wg.Wait()
}

func (a *Agent) listContainers(ctx context.Context) ([]apiContainer, error) {
	var list []apiContainer
	err := a.docker.get(ctx, "/containers/json", url.Values{"all": {"1"}}, &list)
	return list, err
}

// resolveCtr finds a container by name or id and returns its canonical name.
func (a *Agent) resolveCtr(ctx context.Context, name string) (string, string, error) {
	if !ctrNameRe.MatchString(name) {
		return "", "", bad("nama container tidak valid")
	}
	var info struct {
		ID   string `json:"Id"`
		Name string `json:"Name"`
	}
	if err := a.docker.get(ctx, "/containers/"+url.PathEscape(name)+"/json", nil, &info); err != nil {
		return "", "", err
	}
	return info.ID, strings.TrimPrefix(info.Name, "/"), nil
}

var secretKeyRe = []string{"PASS", "SECRET", "TOKEN", "KEY", "PWD", "CREDENTIAL", "AUTH", "PRIVATE", "DSN", "DATABASE_URL"}

func looksSecret(k string) bool {
	k = strings.ToUpper(k)
	for _, s := range secretKeyRe {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

func (a *Agent) registerDocker() {
	type nameP struct {
		Name string `json:"name"`
	}
	a.register(
		&Action{Name: "docker.list", Min: wire.RoleViewer, Run: func(c *Call, p json.RawMessage) (any, error) {
			list, err := a.listContainers(c.Ctx)
			if err != nil {
				return nil, err
			}
			cfg := a.cfg.get()
			hostMem := readMem().Total
			var running []string
			out := make([]map[string]any, 0, len(list))
			stats.mu.Lock()
			stale := time.Since(stats.last) > 8*time.Second
			for _, x := range list {
				name := ctrName(x)
				ports := []string{}
				seen := map[string]bool{}
				for _, pt := range x.Ports {
					s := strconv.Itoa(pt.PrivatePort) + "/" + pt.Type
					if pt.PublicPort > 0 {
						ip := pt.IP
						if ip == "::" {
							continue
						}
						s = ip + ":" + strconv.Itoa(pt.PublicPort) + "→" + s
					}
					if !seen[s] {
						seen[s] = true
						ports = append(ports, s)
					}
				}
				sort.Strings(ports)
				item := map[string]any{
					"id": x.ID[:12], "name": name, "image": x.Image, "state": x.State, "status": x.Status,
					"created": x.Created, "ports": ports,
					"project":   x.Labels["com.docker.compose.project"],
					"service":   x.Labels["com.docker.compose.service"],
					"protected": cfg.isProtected(name), "self": a.self[name],
				}
				if x.State == "running" {
					running = append(running, x.ID)
					if s, ok := stats.m[x.ID]; ok {
						item["cpu"], item["mem"] = s.CPU, s.Mem
						if lim, ok := stats.limits[x.ID]; ok {
							item["limits"] = true
							if lim.Mem > 0 {
								item["memLimit"] = lim.Mem
							}
							if lim.CPU > 0 {
								item["cpuLimit"] = lim.CPU
							}
						} else if s.MemLimit > 0 && s.MemLimit < hostMem {
							item["memLimit"] = s.MemLimit
						}
					}
				}
				out = append(out, item)
			}
			stats.mu.Unlock()
			if stale {
				go a.refreshStats(running)
			}
			sort.Slice(out, func(i, j int) bool {
				pi, pj := out[i]["project"].(string), out[j]["project"].(string)
				if pi != pj {
					return pi < pj
				}
				return out[i]["name"].(string) < out[j]["name"].(string)
			})
			return out, nil
		}},
		&Action{Name: "docker.inspect", Min: wire.RoleOperator, Audit: auditNone,
			Target: func(p json.RawMessage) string { return field(p, "name") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q nameP
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				if !ctrNameRe.MatchString(q.Name) {
					return nil, bad("nama container tidak valid")
				}
				var x struct {
					ID           string `json:"Id"`
					Name         string `json:"Name"`
					Created      string `json:"Created"`
					RestartCount int    `json:"RestartCount"`
					State        struct {
						Status     string `json:"Status"`
						StartedAt  string `json:"StartedAt"`
						FinishedAt string `json:"FinishedAt"`
						ExitCode   int    `json:"ExitCode"`
						OOMKilled  bool   `json:"OOMKilled"`
						Health     *struct {
							Status string `json:"Status"`
						} `json:"Health"`
					} `json:"State"`
					Config struct {
						Image  string            `json:"Image"`
						Env    []string          `json:"Env"`
						Cmd    []string          `json:"Cmd"`
						Labels map[string]string `json:"Labels"`
						User   string            `json:"User"`
					} `json:"Config"`
					HostConfig struct {
						RestartPolicy struct {
							Name string `json:"Name"`
						} `json:"RestartPolicy"`
						Memory   int64 `json:"Memory"`
						NanoCpus int64 `json:"NanoCpus"`
					} `json:"HostConfig"`
					Mounts []struct {
						Type        string `json:"Type"`
						Name        string `json:"Name"`
						Source      string `json:"Source"`
						Destination string `json:"Destination"`
						RW          bool   `json:"RW"`
					} `json:"Mounts"`
					NetworkSettings struct {
						Networks map[string]struct {
							IPAddress string   `json:"IPAddress"`
							Aliases   []string `json:"Aliases"`
						} `json:"Networks"`
					} `json:"NetworkSettings"`
				}
				if err := a.docker.get(c.Ctx, "/containers/"+url.PathEscape(q.Name)+"/json", nil, &x); err != nil {
					return nil, err
				}
				env := make([]map[string]any, 0, len(x.Config.Env))
				for _, kv := range x.Config.Env {
					k, v, _ := strings.Cut(kv, "=")
					secret := looksSecret(k)
					if secret && c.Role < wire.RoleAdmin {
						v = "••••••"
					}
					env = append(env, map[string]any{"key": k, "value": v, "secret": secret})
				}
				nets := []map[string]any{}
				for n, s := range x.NetworkSettings.Networks {
					nets = append(nets, map[string]any{"name": n, "ip": s.IPAddress})
				}
				health := ""
				if x.State.Health != nil {
					health = x.State.Health.Status
				}
				return map[string]any{
					"id": x.ID[:12], "name": strings.TrimPrefix(x.Name, "/"), "image": x.Config.Image, "created": x.Created,
					"state": x.State.Status, "startedAt": x.State.StartedAt, "finishedAt": x.State.FinishedAt,
					"exitCode": x.State.ExitCode, "oomKilled": x.State.OOMKilled, "health": health,
					"restartCount": x.RestartCount, "restartPolicy": x.HostConfig.RestartPolicy.Name,
					"memoryLimit": x.HostConfig.Memory, "cpuLimit": float64(x.HostConfig.NanoCpus) / 1e9,
					"cmd": x.Config.Cmd, "user": x.Config.User, "env": env, "mounts": x.Mounts, "networks": nets,
					"project":    x.Config.Labels["com.docker.compose.project"],
					"service":    x.Config.Labels["com.docker.compose.service"],
					"workingDir": x.Config.Labels["com.docker.compose.project.working_dir"],
					"configFile": x.Config.Labels["com.docker.compose.project.config_files"],
				}, nil
			}},
		&Action{Name: "docker.logs", Min: wire.RoleOperator, Timeout: 30 * time.Second,
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					Name  string `json:"name"`
					Tail  int    `json:"tail"`
					Since int64  `json:"since"`
				}
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				if !ctrNameRe.MatchString(q.Name) {
					return nil, bad("nama container tidak valid")
				}
				if q.Tail <= 0 {
					q.Tail = a.cfg.get().LogTail
				}
				if q.Tail > 10000 {
					q.Tail = 10000
				}
				var info struct {
					Config struct {
						Tty bool `json:"Tty"`
					} `json:"Config"`
				}
				if err := a.docker.get(c.Ctx, "/containers/"+url.PathEscape(q.Name)+"/json", nil, &info); err != nil {
					return nil, err
				}
				v := url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}, "tail": {strconv.Itoa(q.Tail)}}
				if q.Since > 0 {
					v.Set("since", strconv.FormatInt(q.Since, 10))
				}
				resp, err := a.docker.req(c.Ctx, "GET", "/containers/"+url.PathEscape(q.Name)+"/logs", v, nil)
				if err != nil {
					return nil, err
				}
				defer resp.Body.Close()
				out := &capWriter{max: 4 << 20}
				if info.Config.Tty {
					_, _ = io.Copy(out, resp.Body)
				} else if err := demux(resp.Body, out, out); err != nil {
					return nil, err
				}
				return map[string]any{"text": out.buf.String(), "truncated": out.cut, "at": time.Now().Unix()}, nil
			}},
		&Action{Name: "docker.power", Min: wire.RoleOperator, Audit: auditChange, Timeout: 90 * time.Second,
			Target: func(p json.RawMessage) string { return field(p, "name", "op") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					Name string `json:"name"`
					Op   string `json:"op"`
				}
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				switch q.Op {
				case "start", "stop", "restart", "pause", "unpause":
				default:
					return nil, bad("operasi tidak dikenal")
				}
				id, name, err := a.resolveCtr(c.Ctx, q.Name)
				if err != nil {
					return nil, err
				}
				if a.self[name] && q.Op != "start" {
					return nil, denied("container dashboard ini tidak bisa dihentikan dari dashboard sendiri; pakai SSH")
				}
				if a.cfg.get().isProtected(name) && c.Role < wire.RoleAdmin {
					return nil, denied("%s dilindungi: hanya admin yang boleh %s", name, q.Op)
				}
				v := url.Values{}
				if q.Op == "stop" || q.Op == "restart" {
					v.Set("t", "20")
				}
				if err := a.docker.post(c.Ctx, "/containers/"+id+"/"+q.Op, v, nil, nil); err != nil {
					return nil, err
				}
				stats.mu.Lock()
				stats.last = time.Time{}
				stats.mu.Unlock()
				return map[string]any{"name": name, "op": q.Op}, nil
			}},
		&Action{Name: "docker.images", Min: wire.RoleViewer, Run: func(c *Call, p json.RawMessage) (any, error) {
			var imgs []struct {
				ID       string   `json:"Id"`
				RepoTags []string `json:"RepoTags"`
				Size     int64    `json:"Size"`
				Created  int64    `json:"Created"`
			}
			if err := a.docker.get(c.Ctx, "/images/json", nil, &imgs); err != nil {
				return nil, err
			}
			ctrs, err := a.listContainers(c.Ctx)
			if err != nil {
				return nil, err
			}
			use := map[string][]string{}
			for _, x := range ctrs {
				use[x.ImageID] = append(use[x.ImageID], ctrName(x))
			}
			out := make([]map[string]any, 0, len(imgs))
			for _, im := range imgs {
				tags := im.RepoTags
				if len(tags) == 0 || (len(tags) == 1 && tags[0] == "<none>:<none>") {
					tags = []string{}
				}
				users := use[im.ID]
				if users == nil {
					users = []string{}
				}
				out = append(out, map[string]any{"id": strings.TrimPrefix(im.ID, "sha256:")[:12], "tags": tags, "size": im.Size, "created": im.Created, "usedBy": users})
			}
			sort.Slice(out, func(i, j int) bool { return out[i]["size"].(int64) > out[j]["size"].(int64) })
			return out, nil
		}},
		&Action{Name: "docker.image.remove", Min: wire.RoleAdmin, Audit: auditChange,
			Target: func(p json.RawMessage) string { return field(p, "id") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					ID string `json:"id"`
				}
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				if !ctrNameRe.MatchString(q.ID) {
					return nil, bad("id image tidak valid")
				}
				return nil, a.docker.del(c.Ctx, "/images/"+url.PathEscape(q.ID), nil)
			}},
		&Action{Name: "docker.prune", Min: wire.RoleAdmin, Audit: auditChange, Timeout: 5 * time.Minute,
			Target: func(p json.RawMessage) string { return field(p, "what") },
			Run: func(c *Call, p json.RawMessage) (any, error) {
				var q struct {
					What string `json:"what"`
				}
				if err := decode(p, &q); err != nil {
					return nil, err
				}
				var path string
				v := url.Values{}
				switch q.What {
				case "images":
					path = "/images/prune"
					v.Set("filters", `{"dangling":["true"]}`)
				case "build":
					path = "/build/prune"
				default:
					return nil, bad("pilih images atau build")
				}
				var r struct {
					SpaceReclaimed int64 `json:"SpaceReclaimed"`
				}
				if err := a.docker.post(c.Ctx, path, v, nil, &r); err != nil {
					return nil, err
				}
				return map[string]any{"reclaimed": r.SpaceReclaimed}, nil
			}},
		&Action{Name: "docker.volumes", Min: wire.RoleViewer, Timeout: 2 * time.Minute, Run: func(c *Call, p json.RawMessage) (any, error) {
			var df struct {
				Volumes []struct {
					Name       string            `json:"Name"`
					Driver     string            `json:"Driver"`
					Mountpoint string            `json:"Mountpoint"`
					CreatedAt  string            `json:"CreatedAt"`
					Labels     map[string]string `json:"Labels"`
					UsageData  struct {
						Size     int64 `json:"Size"`
						RefCount int64 `json:"RefCount"`
					} `json:"UsageData"`
				} `json:"Volumes"`
			}
			if err := a.docker.get(c.Ctx, "/system/df", url.Values{"type": {"volume"}}, &df); err != nil {
				return nil, err
			}
			out := make([]map[string]any, 0, len(df.Volumes))
			for _, v := range df.Volumes {
				out = append(out, map[string]any{"name": v.Name, "driver": v.Driver, "mountpoint": v.Mountpoint, "created": v.CreatedAt,
					"size": v.UsageData.Size, "refs": v.UsageData.RefCount, "project": v.Labels["com.docker.compose.project"]})
			}
			sort.Slice(out, func(i, j int) bool { return out[i]["size"].(int64) > out[j]["size"].(int64) })
			return out, nil
		}},
		&Action{Name: "docker.networks", Min: wire.RoleViewer, Run: func(c *Call, p json.RawMessage) (any, error) {
			var nets []struct {
				Name   string `json:"Name"`
				Driver string `json:"Driver"`
				Scope  string `json:"Scope"`
				IPAM   struct {
					Config []struct {
						Subnet string `json:"Subnet"`
					} `json:"Config"`
				} `json:"IPAM"`
			}
			if err := a.docker.get(c.Ctx, "/networks", nil, &nets); err != nil {
				return nil, err
			}
			out := make([]map[string]any, 0, len(nets))
			for _, n := range nets {
				sub := ""
				if len(n.IPAM.Config) > 0 {
					sub = n.IPAM.Config[0].Subnet
				}
				out = append(out, map[string]any{"name": n.Name, "driver": n.Driver, "scope": n.Scope, "subnet": sub})
			}
			return out, nil
		}},
	)
}
