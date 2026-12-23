// Package docker fala com a API do Docker pelo socket Unix, só com a biblioteca padrão.
package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// ProjectLabel é o rótulo que o Compose põe em cada container.
const ProjectLabel = "com.docker.compose.project"

// Client é seguro para uso concorrente.
type Client struct{ http *http.Client }

// New cria um cliente para o socket informado.
func New(socket string) *Client {
	return &Client{&http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		MaxIdleConnsPerHost: 8,
	}}}
}

// Container é o resumo devolvido pela listagem do Docker.
type Container struct {
	ID     string
	Names  []string
	Image  string
	State  string
	Status string
	Labels map[string]string
}

// Name devolve o nome sem a barra inicial.
func (c Container) Name() string {
	if len(c.Names) == 0 {
		return c.ID[:min(12, len(c.ID))]
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

func (d *Client) do(ctx context.Context, method, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, nil)
	if err != nil {
		return nil, err
	}
	res, err := d.http.Do(req)
	if err != nil {
		return nil, err
	}
	// 304: já estava no estado pedido.
	if res.StatusCode >= 400 {
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		return nil, fmt.Errorf("docker %d: %s", res.StatusCode, bytes.TrimSpace(b))
	}
	return res, nil
}

func (d *Client) get(ctx context.Context, path string, v any) error {
	res, err := d.do(ctx, http.MethodGet, path)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return json.NewDecoder(res.Body).Decode(v)
}

// List lista todos os containers, inclusive os parados.
func (d *Client) List(ctx context.Context) (out []Container, err error) {
	return out, d.get(ctx, "/containers/json?all=1", &out)
}

// Project lista os containers de um projeto Compose.
func (d *Client) Project(ctx context.Context, name string) (out []Container, err error) {
	all, err := d.List(ctx)
	for _, c := range all {
		if name != "" && c.Labels[ProjectLabel] == name {
			out = append(out, c)
		}
	}
	return out, err
}

// Act executa start, stop ou restart em um container.
func (d *Client) Act(ctx context.Context, id, action string) error {
	res, err := d.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/"+action)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// IPs devolve os endereços do container nas redes do Docker.
func (d *Client) IPs(ctx context.Context, id string) (out []string, err error) {
	var info struct {
		NetworkSettings struct {
			Networks map[string]struct{ IPAddress string }
		}
	}
	if err := d.get(ctx, "/containers/"+url.PathEscape(id)+"/json", &info); err != nil {
		return nil, err
	}
	for _, n := range info.NetworkSettings.Networks {
		if n.IPAddress != "" {
			out = append(out, n.IPAddress)
		}
	}
	return out, nil
}

// HasVolume diz se um volume já existe.
func (d *Client) HasVolume(ctx context.Context, name string) (bool, error) {
	var out struct{ Volumes []struct{ Name string } }
	f, _ := json.Marshal(map[string][]string{"name": {name}})
	if err := d.get(ctx, "/volumes?filters="+url.QueryEscape(string(f)), &out); err != nil {
		return false, err
	}
	for _, v := range out.Volumes { // o filtro do Docker aceita parte do nome
		if v.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// Image é uma imagem guardada no disco.
type Image struct {
	ID       string `json:"Id"`
	RepoTags []string
	Size     int64
}

// Images lista as imagens de um repositório, inclusive as que perderam a versão.
func (d *Client) Images(ctx context.Context, repo string) (out []Image, err error) {
	f, _ := json.Marshal(map[string][]string{"reference": {repo}})
	return out, d.get(ctx, "/images/json?filters="+url.QueryEscape(string(f)), &out)
}

// RemoveImage apaga uma imagem que não esteja em uso.
func (d *Client) RemoveImage(ctx context.Context, name string) error {
	res, err := d.do(ctx, http.MethodDelete, "/images/"+(&url.URL{Path: name}).EscapedPath())
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// Stats traz só os campos que o painel usa.
type Stats struct {
	CPU struct {
		Usage struct {
			Total uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
	} `json:"cpu_stats"`
	Memory struct {
		Usage uint64            `json:"usage"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
}

// Stats lê o consumo atual, sem esperar uma segunda amostra.
func (d *Client) Stats(ctx context.Context, id string) (s Stats, err error) {
	return s, d.get(ctx, "/containers/"+url.PathEscape(id)+"/stats?stream=false&one-shot=true", &s)
}

// Logs devolve as últimas 300 linhas, com data e hora.
func (d *Client) Logs(ctx context.Context, id string) ([]byte, error) {
	var info struct{ Config struct{ Tty bool } }
	p := "/containers/" + url.PathEscape(id)
	if err := d.get(ctx, p+"/json", &info); err != nil {
		return nil, err
	}
	res, err := d.do(ctx, http.MethodGet, p+"/logs?stdout=1&stderr=1&timestamps=1&tail=300")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if !info.Config.Tty {
		b = demux(b)
	}
	return bytes.ToValidUTF8(b, []byte("\uFFFD")), nil
}

// demux tira o cabeçalho de 8 bytes que o Docker põe em cada trecho de log.
func demux(b []byte) []byte {
	var out []byte
	for len(b) >= 8 {
		n := min(uint64(binary.BigEndian.Uint32(b[4:8])), uint64(len(b)-8))
		out = append(out, b[8:8+n]...)
		b = b[8+n:]
	}
	return out
}
