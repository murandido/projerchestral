// Package monitor junta o consumo da máquina e dos projetos em uma única leitura.
package monitor

import (
	"context"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/murandido/projerchestral/internal/docker"
)

// Host é o consumo da máquina inteira.
type Host struct {
	CPU       *float64 `json:"cpu"` // % da máquina; nulo na primeira leitura
	MemUsed   uint64   `json:"memUsed"`
	MemTotal  uint64   `json:"memTotal"`
	DiskUsed  uint64   `json:"diskUsed"`
	DiskTotal uint64   `json:"diskTotal"`
	Uptime    float64  `json:"uptime"`
}

// Container é o estado de um container para a tela.
type Container struct {
	Name   string   `json:"name"`
	Image  string   `json:"image"`
	State  string   `json:"state"`
	Status string   `json:"status"`
	CPU    *float64 `json:"cpu"`
	Mem    uint64   `json:"mem"`
}

// Project agrupa os containers de um projeto Compose.
type Project struct {
	Name       string      `json:"name"`
	Containers []Container `json:"containers"`
}

// State é a resposta de /api/state.
type State struct {
	Host     Host      `json:"host"`
	Projects []Project `json:"projects"`
	Loose    int       `json:"loose"` // containers fora do Compose
}

type cpuSample struct {
	used uint64
	at   time.Time
}

// Collector guarda a amostra anterior, necessária para calcular CPU.
type Collector struct {
	dk       *docker.Client
	mu       sync.Mutex
	last     *State
	lastAt   time.Time
	prev     map[string]cpuSample
	hostBusy uint64
	hostAll  uint64
}

// New cria um Collector para o Docker informado.
func New(dk *docker.Client) *Collector {
	return &Collector{dk: dk, prev: map[string]cpuSample{}}
}

// Expire força uma leitura nova na próxima chamada.
func (c *Collector) Expire() { c.mu.Lock(); c.last = nil; c.mu.Unlock() }

// Get reaproveita a leitura por 2 s, para várias abas custarem o mesmo que uma.
func (c *Collector) Get(ctx context.Context) (*State, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last != nil && time.Since(c.lastAt) < 2*time.Second {
		return c.last, nil
	}
	list, err := c.dk.List(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]Container, len(list))
	samples := make([]cpuSample, len(list))
	var wg sync.WaitGroup
	for i, ct := range list {
		views[i] = Container{Name: ct.Name(), Image: ct.Image, State: ct.State, Status: ct.Status}
		if ct.State != "running" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := c.dk.Stats(ctx, ct.ID)
			if err != nil {
				return
			}
			samples[i] = cpuSample{s.CPU.Usage.Total, time.Now()}
			// Mesma conta do "docker stats": desconta o cache de arquivos.
			if in := s.Memory.Stats["inactive_file"]; in < s.Memory.Usage {
				views[i].Mem = s.Memory.Usage - in
			}
		}()
	}
	wg.Wait()

	next := map[string]cpuSample{}
	groups := map[string]*Project{}
	st := &State{Projects: []Project{}, Host: c.host()}
	for i, ct := range list {
		if now := samples[i]; !now.at.IsZero() {
			if p, ok := c.prev[ct.ID]; ok && now.used >= p.used && now.at.After(p.at) {
				v := float64(now.used-p.used) / float64(now.at.Sub(p.at).Nanoseconds()) / float64(runtime.NumCPU()) * 100
				views[i].CPU = &v
			}
			next[ct.ID] = now
		}
		name := ct.Labels[docker.ProjectLabel]
		if name == "" {
			st.Loose++
			continue
		}
		if groups[name] == nil {
			groups[name] = &Project{Name: name}
		}
		groups[name].Containers = append(groups[name].Containers, views[i])
	}
	for _, g := range groups {
		sort.Slice(g.Containers, func(a, b int) bool { return g.Containers[a].Name < g.Containers[b].Name })
		st.Projects = append(st.Projects, *g)
	}
	sort.Slice(st.Projects, func(a, b int) bool { return st.Projects[a].Name < st.Projects[b].Name })
	c.prev, c.last, c.lastAt = next, st, time.Now()
	return st, nil
}

func (c *Collector) host() (h Host) {
	if b, err := os.ReadFile("/proc/stat"); err == nil {
		line, _, _ := strings.Cut(string(b), "\n")
		var all, idle uint64
		for i, f := range strings.Fields(line) {
			if i == 0 || i > 8 { // guest já está dentro de user
				continue
			}
			n, _ := strconv.ParseUint(f, 10, 64)
			all += n
			if i == 4 || i == 5 { // idle e iowait
				idle += n
			}
		}
		busy := all - idle
		if c.hostAll > 0 && all > c.hostAll && busy >= c.hostBusy {
			v := float64(busy-c.hostBusy) / float64(all-c.hostAll) * 100
			h.CPU = &v
		}
		c.hostBusy, c.hostAll = busy, all
	}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		m := map[string]uint64{}
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(l); len(f) > 1 {
				n, _ := strconv.ParseUint(f[1], 10, 64)
				m[f[0]] = n << 10
			}
		}
		h.MemTotal, h.MemUsed = m["MemTotal:"], m["MemTotal:"]-m["MemAvailable:"]
	}
	var fs syscall.Statfs_t
	if syscall.Statfs("/", &fs) == nil {
		bs := uint64(fs.Bsize)
		h.DiskUsed = (fs.Blocks - fs.Bfree) * bs
		h.DiskTotal = h.DiskUsed + fs.Bavail*bs
	}
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			h.Uptime, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	return h
}
