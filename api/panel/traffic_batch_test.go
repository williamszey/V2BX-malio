package panel

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync"
	"testing"

	"github.com/InazumaV/V2bX/common/trafficoutbox"
	"github.com/InazumaV/V2bX/conf"
)

type trafficFixture struct {
	sync.Mutex
	shots       [][]byte
	ids         map[string]bool
	billed      int64
	dropFirst   bool
	rejectFirst bool
}

func (p *trafficFixture) serve(w http.ResponseWriter, r *http.Request) {
	p.Lock()
	defer p.Unlock()

	if r.Method != http.MethodPost || r.URL.Path != "/mod_mu/users/traffic" || r.URL.Query().Get("node_id") != "4" {
		http.Error(w, "Unexpected traffic endpoint", http.StatusBadRequest)
		return
	}
	var payload struct {
		BatchID *string `json:"batch_id"`
		Data    []struct {
			Up   int64 `json:"u"`
			Down int64 `json:"d"`
		} `json:"data"`
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p.shots = append(p.shots, raw)
	if p.rejectFirst && len(p.shots) == 1 {
		_, _ = w.Write([]byte(`{"ret":0}`))
		return
	}
	if payload.BatchID == nil || !p.ids[*payload.BatchID] {
		for _, row := range payload.Data {
			p.billed += row.Up + row.Down
		}
		if payload.BatchID != nil {
			p.ids[*payload.BatchID] = true
		}
	}
	if p.dropFirst && len(p.shots) == 1 {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			panic(err)
		}
		_ = conn.Close()
		return
	}
	_, _ = w.Write([]byte(`{"ret":1}`))
}

func trafficClient(t *testing.T, url string) *SSPanelClient {
	t.Helper()
	c, err := NewSSPanel(&conf.ApiConfig{APIHost: url, NodeID: 4, NodeType: "vless", Key: "fixture-key"})
	if err != nil {
		t.Fatal(err)
	}
	c.client.SetRetryCount(0)
	return c
}

func sendTraffic(c *SSPanelClient) func(string, []UserTraffic) error {
	return func(id string, data []UserTraffic) error { return c.reportUserTraffic(data, id) }
}

func TestBatchDisconnectRetry(t *testing.T) {
	fixture := &trafficFixture{ids: map[string]bool{}, dropFirst: true}
	server := httptest.NewServer(http.HandlerFunc(fixture.serve))
	defer server.Close()
	c := trafficClient(t, server.URL)
	dir := t.TempDir()
	q := trafficoutbox.New[UserTraffic](dir)
	if err := q.Save([]UserTraffic{{UID: 1, Upload: 120, Download: 30}}); err != nil {
		t.Fatal(err)
	}
	if err := q.Flush(sendTraffic(c)); err == nil {
		t.Fatal("Expected a lost acknowledgement")
	}
	if err := q.Flush(sendTraffic(c)); err != nil {
		t.Fatal(err)
	}
	if err := q.Flush(sendTraffic(c)); err != nil {
		t.Fatal(err)
	}
	fixture.Lock()
	defer fixture.Unlock()
	if len(fixture.shots) != 2 || len(fixture.ids) != 1 || fixture.billed != 150 ||
		string(fixture.shots[0]) != string(fixture.shots[1]) {
		t.Fatalf("Expected two identical requests and one charge; got %d requests and %d bytes", len(fixture.shots), fixture.billed)
	}
	t.Log("2 identical requests; only 150 bytes charged")
}

func TestBatchRestart(t *testing.T) {
	fixture := &trafficFixture{ids: map[string]bool{}, dropFirst: true}
	server := httptest.NewServer(http.HandlerFunc(fixture.serve))
	defer server.Close()
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"first", "restart"} {
		cmd := exec.Command(exe, "-test.run=^TestTrafficBatchWorker$")
		cmd.Env = append(os.Environ(), "V2BX_TEST_WORKER="+mode, "V2BX_TEST_QUEUE="+dir, "V2BX_TEST_URL="+server.URL)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", mode, err, out)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("Expected queue cleared: %v (%v)", entries, err)
	}
	fixture.Lock()
	defer fixture.Unlock()
	if len(fixture.shots) != 2 || len(fixture.ids) != 1 || fixture.billed != 350 ||
		string(fixture.shots[0]) != string(fixture.shots[1]) {
		t.Fatalf("Restart did not replay original batch exactly: %d requests, %d bytes", len(fixture.shots), fixture.billed)
	}
	t.Log("2 separate processes; persisted batch resent; only 350 bytes charged")
}

func TestTrafficBatchWorker(t *testing.T) {
	mode := os.Getenv("V2BX_TEST_WORKER")
	if mode == "" {
		t.Skip("launcher only")
	}
	c := trafficClient(t, os.Getenv("V2BX_TEST_URL"))
	q := trafficoutbox.New[UserTraffic](os.Getenv("V2BX_TEST_QUEUE"))
	if mode == "first" {
		if err := q.Save([]UserTraffic{{UID: 1, Upload: 200, Download: 150}}); err != nil {
			t.Fatal(err)
		}
		if err := q.Flush(sendTraffic(c)); err == nil {
			t.Fatal("Expected lost acknowledgement")
		}
	} else if err := q.Flush(sendTraffic(c)); err != nil {
		t.Fatal(err)
	}
}

func TestBatchRejectAndLegacyFormat(t *testing.T) {
	fixture := &trafficFixture{ids: map[string]bool{}, rejectFirst: true}
	server := httptest.NewServer(http.HandlerFunc(fixture.serve))
	defer server.Close()
	c := trafficClient(t, server.URL)
	q := trafficoutbox.New[UserTraffic](t.TempDir())
	data := []UserTraffic{{UID: 1, Upload: 55, Download: 20}}
	if err := q.Save(data); err != nil {
		t.Fatal(err)
	}
	if err := q.Flush(sendTraffic(c)); err == nil {
		t.Fatal("HTTP 200 with ret=0 must not acknowledge a batch")
	}
	if err := q.Flush(sendTraffic(c)); err != nil {
		t.Fatal(err)
	}
	if err := c.ReportUserTraffic(data); err != nil {
		t.Fatal(err)
	}
	fixture.Lock()
	defer fixture.Unlock()
	if len(fixture.shots) != 3 || len(fixture.ids) != 1 || fixture.billed != 150 ||
		string(fixture.shots[0]) != string(fixture.shots[1]) {
		t.Fatalf("Reject/retry or legacy format differed: %d requests, %d bytes", len(fixture.shots), fixture.billed)
	}
	var legacy map[string]json.RawMessage
	if err := json.Unmarshal(fixture.shots[2], &legacy); err != nil || len(legacy) != 1 || legacy["data"] == nil {
		t.Fatal("Legacy must use the untagged request format")
	}
	t.Log("ret=0 retains the batch; both new and legacy requests accepted")
}
