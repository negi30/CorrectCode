package main

// A tiny client for the launcher (launcher.go), which starts sandboxes for us.
// The API has no way to talk to Docker itself.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

var errImageMissing = fmt.Errorf("sandbox image not found (run `make sandboxes`)")

type dockerClient struct {
	base string
	http *http.Client
}

func newDockerClient(base string) *dockerClient {
	// No global timeout: /wait blocks until the container exits and is
	// bounded per call with a context instead.
	return &dockerClient{base: base, http: &http.Client{}}
}

func (d *dockerClient) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.base+path, rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return d.http.Do(req)
}

func readAPIError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var e struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(b, &e) == nil && e.Message != "" {
		return fmt.Errorf("launcher %d: %s", resp.StatusCode, e.Message)
	}
	return fmt.Errorf("launcher %d: %s", resp.StatusCode, string(b))
}

func (d *dockerClient) create(ctx context.Context, sr SandboxRequest) (string, error) {
	resp, err := d.do(ctx, http.MethodPost, "/sandboxes", sr)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", errImageMissing
	}
	if resp.StatusCode != http.StatusCreated {
		return "", readAPIError(resp)
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.ID == "" {
		return "", fmt.Errorf("could not decode container id")
	}
	return out.ID, nil
}

func (d *dockerClient) start(ctx context.Context, id string) error {
	resp, err := d.do(ctx, http.MethodPost, "/sandboxes/"+id+"/start", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified {
		return readAPIError(resp)
	}
	return nil
}

// wait blocks until the container exits and returns its exit code.
func (d *dockerClient) wait(ctx context.Context, id string) (int, error) {
	resp, err := d.do(ctx, http.MethodPost, "/sandboxes/"+id+"/wait", nil)
	if err != nil {
		return -1, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return -1, readAPIError(resp)
	}
	var out struct {
		StatusCode int `json:"StatusCode"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return -1, err
	}
	return out.StatusCode, nil
}

func (d *dockerClient) oomKilled(ctx context.Context, id string) bool {
	resp, err := d.do(ctx, http.MethodGet, "/sandboxes/"+id+"/json", nil)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var out struct {
		State struct {
			OOMKilled bool `json:"OOMKilled"`
		} `json:"State"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out.State.OOMKilled
}

// logs returns stdout and stderr, each capped at limit bytes.
func (d *dockerClient) logs(ctx context.Context, id string, limit int64) (string, string, error) {
	resp, err := d.do(ctx, http.MethodGet, "/sandboxes/"+id+"/logs", nil)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2*limit+1024))
	stdout, stderr := demuxDockerStream(raw)
	return truncate(stdout, int(limit)), truncate(stderr, int(limit)), nil
}

func (d *dockerClient) remove(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := d.do(ctx, http.MethodDelete, "/sandboxes/"+id, nil)
	if err == nil {
		resp.Body.Close()
	}
}

// list returns the IDs of all sandboxes, running or not.
func (d *dockerClient) list(ctx context.Context) ([]string, error) {
	resp, err := d.do(ctx, http.MethodGet, "/sandboxes", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, readAPIError(resp)
	}
	var out []struct {
		ID string `json:"Id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(out))
	for _, c := range out {
		ids = append(ids, c.ID)
	}
	return ids, nil
}

// demuxDockerStream splits Docker's multiplexed log stream.
// When a container runs without a TTY, every chunk is prefixed by an
// 8-byte header: [stream, 0, 0, 0, size(4 bytes big-endian)].
// stream 1 = stdout, 2 = stderr.
func demuxDockerStream(raw []byte) (string, string) {
	var stdout, stderr bytes.Buffer
	for len(raw) >= 8 {
		stream := raw[0]
		size := int(binary.BigEndian.Uint32(raw[4:8]))
		raw = raw[8:]
		if size > len(raw) {
			size = len(raw)
		}
		if stream == 2 {
			stderr.Write(raw[:size])
		} else {
			stdout.Write(raw[:size])
		}
		raw = raw[size:]
	}
	return stdout.String(), stderr.String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n...[output truncated]"
}
