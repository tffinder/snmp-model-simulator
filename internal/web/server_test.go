package web_test

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
	"github.com/tffinder/snmp-model-simulator/internal/agent"
	"github.com/tffinder/snmp-model-simulator/internal/config"
	"github.com/tffinder/snmp-model-simulator/internal/web"
)

func reserveUDP(t *testing.T) *net.UDPConn {
	t.Helper()
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func newManager(t *testing.T) *agent.Manager {
	t.Helper()
	reservation := reserveUDP(t)
	port := reservation.LocalAddr().(*net.UDPAddr).Port
	reservation.Close()
	c, err := config.Generate(1, port, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	m, err := agent.New(c, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

func request(t *testing.T, h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "http://lab.example"+path, strings.NewReader(body))
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func expectStatus(t *testing.T, w *httptest.ResponseRecorder, status int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("HTTP status = %d, want %d; body=%s", w.Code, status, w.Body.String())
	}
}

func expectJSON(t *testing.T, w *httptest.ResponseRecorder, v any) {
	t.Helper()
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("unexpected JSON content type %q", w.Header().Get("Content-Type"))
	}
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatalf("invalid JSON response: %v; body=%s", err, w.Body.String())
	}
}

func encode(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestOptionalBearerTokenAndPublicHealth(t *testing.T) {
	m := newManager(t)
	for _, token := range []string{"", "test-secret"} {
		t.Run("token="+token, func(t *testing.T) {
			h := web.Handler(m, "v-test", token)
			for _, auth := range []string{"", "Bearer wrong", "Bearer test-secret"} {
				w := request(t, h, http.MethodGet, "/api/health", "", map[string]string{"Authorization": auth})
				expectStatus(t, w, http.StatusOK)
				var health struct {
					Status  string `json:"status"`
					Version string `json:"version"`
					Devices int    `json:"devices"`
					Running int    `json:"running"`
				}
				expectJSON(t, w, &health)
				if health.Status != "ok" || health.Version != "v-test" || health.Devices != 1 || health.Running != 1 {
					t.Fatalf("incorrect health payload: %#v", health)
				}
			}
			for _, path := range []string{"/api/config", "/api/devices", "/api/profiles", "/api/scenarios", "/metrics"} {
				for _, auth := range []string{"", "Bearer wrong", "bearer test-secret", "Bearer test-secret"} {
					w := request(t, h, http.MethodGet, path, "", map[string]string{"Authorization": auth})
					want := http.StatusOK
					if token != "" && auth != "Bearer "+token {
						want = http.StatusUnauthorized
					}
					expectStatus(t, w, want)
					if w.Header().Get("Cache-Control") != "no-store" {
						t.Fatalf("sensitive endpoint %s can be cached", path)
					}
					if want == http.StatusUnauthorized {
						var failure map[string]string
						expectJSON(t, w, &failure)
						if failure["error"] == "" || strings.Contains(w.Body.String(), "public") || strings.Contains(w.Body.String(), token) {
							t.Fatalf("unauthorized request leaked configuration or lacked error: %s", w.Body.String())
						}
					}
				}
			}
		})
	}
}

func TestStaticConsoleIsEmbeddedAndPublic(t *testing.T) {
	h := web.Handler(newManager(t), "v-test", "secret")
	w := request(t, h, http.MethodGet, "/", "", nil)
	expectStatus(t, w, http.StatusOK)
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("unexpected console content type: %q", w.Header().Get("Content-Type"))
	}
	for _, fragment := range []string{"SNMP Lab", "设备模拟工作台", `id="add-dialog"`, "/api/devices", "sessionStorage", "setInterval"} {
		if !strings.Contains(w.Body.String(), fragment) {
			t.Errorf("embedded console missing %q", fragment)
		}
	}
	for key, want := range map[string]string{"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY", "Referrer-Policy": "same-origin"} {
		if got := w.Header().Get(key); got != want {
			t.Errorf("%s=%q, want %q", key, got, want)
		}
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Error("console CSP must reject framing")
	}
}

func TestCrossOriginWritesRejectedWithoutChangingDevice(t *testing.T) {
	m := newManager(t)
	h := web.Handler(m, "v-test", "")
	id := m.Config().Devices[0].ID
	path := "/api/devices/" + id + "/scenario"
	for _, origin := range []string{"http://evil.example", "http://lab.example:9090", "https://lab.example", "//lab.example", "http://user@lab.example", "http://lab.example/", "http://lab.example?query=1", "http://lab.example#fragment", "null", ":%bad"} {
		w := request(t, h, http.MethodPost, path, `{"scenario":"cpu-spike"}`, map[string]string{"Origin": origin})
		expectStatus(t, w, http.StatusForbidden)
		if m.Config().Devices[0].Scenario != "normal" {
			t.Fatalf("rejected origin %q changed device state", origin)
		}
	}
	for _, origin := range []string{"http://lab.example", ""} {
		w := request(t, h, http.MethodPost, path, `{"scenario":"cpu-spike"}`, map[string]string{"Origin": origin})
		expectStatus(t, w, http.StatusOK)
		if m.Config().Devices[0].Scenario != "cpu-spike" {
			t.Fatal("legitimate write did not update scenario")
		}
	}
	// TLS requests must compare against the HTTPS origin rather than HTTP.
	for _, tc := range []struct {
		origin string
		status int
	}{{"https://lab.example", http.StatusOK}, {"http://lab.example", http.StatusForbidden}} {
		r := httptest.NewRequest(http.MethodPost, "https://lab.example"+path, strings.NewReader("{\"scenario\":\"normal\"}"))
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		expectStatus(t, w, tc.status)
	}
}

func TestConfigPutStrictJSONAndAtomicFailure(t *testing.T) {
	m := newManager(t)
	h := web.Handler(m, "v-test", "")
	before := m.Config()
	for _, body := range []string{"", "null", "[]", "{", `{"unknown":true}`, "{} {}", "{} trailing"} {
		w := request(t, h, http.MethodPut, "/api/config", body, nil)
		expectStatus(t, w, http.StatusBadRequest)
		var failure map[string]string
		expectJSON(t, w, &failure)
		if failure["error"] == "" {
			t.Fatalf("malformed configuration %q had no useful error", body)
		}
		if !reflect.DeepEqual(m.Config(), before) {
			t.Fatalf("malformed configuration %q changed running configuration", body)
		}
	}

	changed := before.Clone()
	changed.Devices[0].Name = "Updated through HTTP"
	w := request(t, h, http.MethodPut, "/api/config", encode(t, changed), nil)
	expectStatus(t, w, http.StatusOK)
	var result map[string]bool
	expectJSON(t, w, &result)
	if !result["ok"] || m.Config().Devices[0].Name != changed.Devices[0].Name {
		t.Fatal("valid configuration did not become active")
	}
	before = m.Config()

	// A staged listener must be closed again if a later listener cannot bind.
	staged := reserveUDP(t)
	stagedAddress := staged.LocalAddr().String()
	blocked := reserveUDP(t)
	blockedAddress := blocked.LocalAddr().String()
	staged.Close()
	candidate := before.Clone()
	first := candidate.Devices[0]
	first.ID, first.Listen = "staged-device", stagedAddress
	second := first
	second.ID, second.Listen = "blocked-device", blockedAddress
	candidate.Devices[0].Name = "must not take effect"
	candidate.Devices = append(candidate.Devices, first, second)
	w = request(t, h, http.MethodPut, "/api/config", encode(t, candidate), nil)
	expectStatus(t, w, http.StatusBadRequest)
	if !reflect.DeepEqual(m.Config(), before) {
		t.Fatal("failed configuration partially replaced active devices")
	}
	if statuses := m.Status(); len(statuses) != 1 || !statuses[0].Running || statuses[0].Name != before.Devices[0].Name {
		t.Fatalf("failed configuration changed running status: %#v", statuses)
	}
	addr, err := net.ResolveUDPAddr("udp", stagedAddress)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := net.ListenUDP("udp", addr)
	if err != nil {
		t.Fatalf("failed update leaked staged UDP listener: %v", err)
	}
	probe.Close()
	assertSNMP(t, before.Devices[0])

	w = request(t, h, http.MethodGet, "/api/config", "", nil)
	var fromHTTP config.Config
	expectJSON(t, w, &fromHTTP)
	if !reflect.DeepEqual(fromHTTP, before) {
		t.Fatal("GET /api/config differs from actual active configuration")
	}
}

func assertSNMP(t *testing.T, d config.Device) {
	t.Helper()
	host, portText, err := net.SplitHostPort(d.Listen)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portText)
	client := &gosnmp.GoSNMP{Target: host, Port: uint16(port), Community: d.Community, Version: gosnmp.Version2c, Timeout: time.Second, Retries: 0}
	if err := client.Connect(); err != nil {
		t.Fatal(err)
	}
	defer client.Conn.Close()
	packet, err := client.Get([]string{".1.3.6.1.2.1.1.1.0"})
	if err != nil || packet == nil || len(packet.Variables) != 1 || packet.Variables[0].Type != gosnmp.OctetString {
		t.Fatalf("original SNMP endpoint stopped working after failed update: packet=%#v, err=%v", packet, err)
	}
}

func TestScenarioAndStateEndpoints(t *testing.T) {
	m := newManager(t)
	h := web.Handler(m, "v-test", "")
	id := m.Config().Devices[0].ID
	for _, scenario := range []string{"cpu-spike", "link-down", "device-down", "normal"} {
		w := request(t, h, http.MethodPost, "/api/devices/"+id+"/scenario", encode(t, map[string]string{"scenario": scenario}), nil)
		expectStatus(t, w, http.StatusOK)
		if m.Config().Devices[0].Scenario != scenario || m.Status()[0].Scenario != scenario {
			t.Fatalf("scenario %q was not reflected in configuration and live status", scenario)
		}
	}
	for _, body := range []string{"{", `{"scenario":"unknown"}`, `{"scenario":"normal","extra":true}`, `{"scenario":"cpu-spike"} {}`, `{"scenario":"cpu-spike"} trailing`} {
		w := request(t, h, http.MethodPost, "/api/devices/"+id+"/scenario", body, nil)
		expectStatus(t, w, http.StatusBadRequest)
		if m.Status()[0].Scenario != "normal" {
			t.Fatal("invalid scenario request changed device")
		}
	}
	for _, body := range []string{"{}", "null", `{"enabled":null}`, `{"enabled":"false"}`, `{"enabled":false,"extra":1}`, `{"enabled":false} {}`, `{"enabled":false} trailing`} {
		w := request(t, h, http.MethodPost, "/api/devices/"+id+"/state", body, nil)
		expectStatus(t, w, http.StatusBadRequest)
		if !m.Status()[0].Running {
			t.Fatalf("invalid state request %q stopped device", body)
		}
	}
	for _, enabled := range []bool{false, true} {
		w := request(t, h, http.MethodPost, "/api/devices/"+id+"/state", encode(t, map[string]bool{"enabled": enabled}), nil)
		expectStatus(t, w, http.StatusOK)
		if m.Status()[0].Running != enabled || m.Config().Devices[0].Disabled == enabled {
			t.Fatalf("enabled=%v was not applied consistently", enabled)
		}
		w = request(t, h, http.MethodGet, "/api/health", "", nil)
		var health struct{ Running int }
		expectJSON(t, w, &health)
		if (health.Running == 1) != enabled {
			t.Fatalf("health running count did not reflect enabled=%v: %#v", enabled, health)
		}
	}
	assertSNMP(t, m.Config().Devices[0])
	for path, body := range map[string]string{"/api/devices/missing/scenario": `{"scenario":"normal"}`, "/api/devices/missing/state": `{"enabled":false}`} {
		w := request(t, h, http.MethodPost, path, body, nil)
		expectStatus(t, w, http.StatusBadRequest)
	}
}

func TestMetricsAndUnknownAPIRoute(t *testing.T) {
	m := newManager(t)
	h := web.Handler(m, "v-test", "")
	w := request(t, h, http.MethodGet, "/metrics", "", nil)
	expectStatus(t, w, http.StatusOK)
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("metrics content type: %q", w.Header().Get("Content-Type"))
	}
	for _, metric := range []string{"snmpsim_requests_total", "snmpsim_responses_total", "snmpsim_in_bps", "snmpsim_cpu_percent"} {
		if !bytes.Contains(w.Body.Bytes(), []byte(metric+"{device=")) {
			t.Errorf("metrics output missing %s", metric)
		}
	}
	w = request(t, h, http.MethodGet, "/api/not-an-endpoint", "", nil)
	expectStatus(t, w, http.StatusNotFound)
	var body map[string]string
	expectJSON(t, w, &body)
	if body["error"] == "" {
		t.Error("unknown API endpoint must have a JSON error")
	}
}

func TestEditorConflictsAndCounter64(t *testing.T) {
	m := newManager(t)
	h := web.Handler(m, "test", "")
	cfg := m.Config()
	cfg.Devices[0].Overrides = []config.OIDValue{{OID: ".1.3.6.1.4.1.99999.1.0", Type: "counter64", Value: uint64(9007199254740993)}}
	if err := m.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{}`, `{"devices":null}`} {
		expectStatus(t, request(t, h, "PUT", "/api/config", body, nil), 400)
	}
	read := func() (string, map[string]string) {
		w := request(t, h, "GET", "/api/config", "", nil)
		expectStatus(t, w, 200)
		tag := w.Header().Get("ETag")
		if tag == "" || !strings.Contains(w.Body.String(), `"value":"9007199254740993"`) {
			t.Fatal("missing ETag or imprecise browser value")
		}
		return w.Body.String(), map[string]string{"If-Match": tag}
	}
	for _, action := range []struct{ path, body string }{{"scenario", `{"scenario":"cpu-spike"}`}, {"state", `{"enabled":false}`}} {
		old, headers := read()
		expectStatus(t, request(t, h, "POST", "/api/devices/device-0001/"+action.path, action.body, nil), 200)
		expectStatus(t, request(t, h, "PUT", "/api/config", old, headers), 412)
	}
	if m.Status()[0].Running || m.Status()[0].Scenario != "cpu-spike" {
		t.Fatal("stale editor replaced live changes")
	}
	current, headers := read()
	expectStatus(t, request(t, h, "PUT", "/api/config", strings.Replace(current, "generic-switch-001", "new name", 1), headers), 200)
	expectStatus(t, request(t, h, "PUT", "/api/config", current, headers), 412)
	_, headers = read()
	expectStatus(t, request(t, h, "PUT", "/api/config", `{"devices":[]}`, headers), 200)
	if len(m.Status()) != 0 {
		t.Fatal("cannot intentionally clear devices")
	}
}
