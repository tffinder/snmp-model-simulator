package agent

import (
	"bytes"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
	"github.com/tffinder/snmp-model-simulator/internal/config"
	"github.com/tffinder/snmp-model-simulator/internal/model"
)

var testMIB = []gosnmp.SnmpPDU{
	{Name: ".1.3.6.1.2.1.1.1.0", Type: gosnmp.OctetString, Value: "simulated device"},
	{Name: ".1.3.6.1.2.1.2.2.1.10.2", Type: gosnmp.Counter32, Value: uint32(42)},
	{Name: ".1.3.6.1.2.1.2.2.1.10.10", Type: gosnmp.Counter32, Value: uint32(43)},
	{Name: ".1.3.6.1.2.1.31.1.1.1.6.1", Type: gosnmp.Counter64, Value: uint64(9007199254740993)},
	{Name: ".1.3.6.1.4.1.99999.1.0", Type: gosnmp.Integer, Value: 7},
}

func testOID(index int) string { return ".1.3.6.1.4.1.99999.1." + strconv.Itoa(index) }

func request(version gosnmp.SnmpVersion, kind gosnmp.PDUType, names ...string) *gosnmp.SnmpPacket {
	req := &gosnmp.SnmpPacket{Version: version, Community: "lab", PDUType: kind, RequestID: 1234}
	for _, name := range names {
		req.Variables = append(req.Variables, gosnmp.SnmpPDU{Name: name, Type: gosnmp.Null})
	}
	return req
}

func TestGetVersionSemanticsAndMetadata(t *testing.T) {
	req := request(gosnmp.Version2c, gosnmp.GetRequest, "1.3.6.1.2.1.1.1.0", ".1.3.6.1.2.1.1.1.8", ".1.3.6.1.4.1.88888.1.0")
	out := Respond(req, testMIB)
	if out.RequestID != req.RequestID || out.Community != req.Community || out.Version != req.Version || out.PDUType != gosnmp.GetResponse {
		t.Fatalf("response metadata changed: %#v", out)
	}
	if out.Error != gosnmp.NoError || len(out.Variables) != 3 || out.Variables[0].Value != "simulated device" || out.Variables[1].Type != gosnmp.NoSuchInstance || out.Variables[2].Type != gosnmp.NoSuchObject {
		t.Fatalf("unexpected v2 response: %#v", out)
	}
	req.Version = gosnmp.Version1
	out = Respond(req, testMIB)
	if out.Error != gosnmp.NoSuchName || out.ErrorIndex != 2 || !reflect.DeepEqual(out.Variables, req.Variables) {
		t.Fatalf("v1 must return original varbinds and first error index: %#v", out)
	}
	if out := Respond(request(gosnmp.Version1, gosnmp.GetRequest, testMIB[3].Name), testMIB); out.Error != gosnmp.NoSuchName {
		t.Fatalf("v1 exposed Counter64: %#v", out)
	}
}

func TestGetNextNumericOrderingAndV1Counter64Skip(t *testing.T) {
	out := Respond(request(gosnmp.Version2c, gosnmp.GetNextRequest, testMIB[1].Name, ".1.3.6.1.2.1.31", testMIB[4].Name), testMIB)
	if out.Variables[0].Name != testMIB[2].Name || out.Variables[1].Type != gosnmp.Counter64 || out.Variables[2].Type != gosnmp.EndOfMibView {
		t.Fatalf("unexpected GETNEXT: %#v", out.Variables)
	}
	out = Respond(request(gosnmp.Version1, gosnmp.GetNextRequest, testMIB[2].Name), testMIB)
	if out.Error != gosnmp.NoError || out.Variables[0].Name != testMIB[4].Name {
		t.Fatalf("v1 GETNEXT must skip Counter64: %#v", out)
	}
	out = Respond(request(gosnmp.Version1, gosnmp.GetNextRequest, testMIB[4].Name), testMIB)
	if out.Error != gosnmp.NoSuchName || out.ErrorIndex != 1 {
		t.Fatalf("v1 end-of-MIB semantics: %#v", out)
	}
}

func TestBulkNonRepeatersAndEndOfMIB(t *testing.T) {
	req := request(gosnmp.Version2c, gosnmp.GetBulkRequest, ".1.3.6.1.2.1.1", testMIB[1].Name, testMIB[4].Name)
	req.NonRepeaters, req.MaxRepetitions = 1, 10
	out := Respond(req, testMIB)
	want := []struct {
		name string
		kind gosnmp.Asn1BER
	}{
		{testMIB[0].Name, gosnmp.OctetString},
		{testMIB[2].Name, gosnmp.Counter32}, {testMIB[4].Name, gosnmp.EndOfMibView},
		{testMIB[3].Name, gosnmp.Counter64}, {testMIB[4].Name, gosnmp.EndOfMibView},
		{testMIB[4].Name, gosnmp.Integer}, {testMIB[4].Name, gosnmp.EndOfMibView},
		{testMIB[4].Name, gosnmp.EndOfMibView}, {testMIB[4].Name, gosnmp.EndOfMibView},
	}
	if len(out.Variables) != len(want) {
		t.Fatalf("got %d varbinds, want %d: %#v", len(out.Variables), len(want), out.Variables)
	}
	for i, value := range want {
		if out.Variables[i].Name != value.name || out.Variables[i].Type != value.kind {
			t.Errorf("bulk row %d got %#v, want %#v", i, out.Variables[i], value)
		}
	}
	req.MaxRepetitions = 0
	if out := Respond(req, testMIB); len(out.Variables) != 1 {
		t.Fatalf("zero repetitions should preserve only non-repeaters: %#v", out)
	}
	req.NonRepeaters = 100
	if out := Respond(req, testMIB); len(out.Variables) != 3 {
		t.Fatalf("non-repeaters must clamp to request length: %#v", out)
	}
	req.Version = gosnmp.Version1
	if out := Respond(req, testMIB); out != nil {
		t.Fatal("SNMPv1 does not support GETBULK")
	}
}

func TestBulkResponseAndRequestLimits(t *testing.T) {
	values := make([]gosnmp.SnmpPDU, 0, 1000)
	for i := 0; i < 1000; i++ {
		// A single column with numeric instance ordering.
		values = append(values, gosnmp.SnmpPDU{Name: testOID(i), Type: gosnmp.Integer, Value: i})
	}
	req := request(gosnmp.Version2c, gosnmp.GetBulkRequest, ".1.3.6.1", ".1.3.6.1", ".1.3.6.1", ".1.3.6.1", ".1.3.6.1")
	req.MaxRepetitions = 1000
	if out := Respond(req, values); len(out.Variables) != 512 || out.Error != gosnmp.NoError {
		t.Fatalf("GETBULK response must respect varbind cap: count=%d error=%v", len(out.Variables), out.Error)
	}
	req.Variables = make([]gosnmp.SnmpPDU, 129)
	if out := Respond(req, values); out.Error != gosnmp.TooBig || len(out.Variables) != 0 {
		t.Fatalf("oversized request must fail without processing: %#v", out)
	}
}

func TestReadOnlySetAndUnsupportedPDU(t *testing.T) {
	for _, version := range []gosnmp.SnmpVersion{gosnmp.Version1, gosnmp.Version2c} {
		req := request(version, gosnmp.SetRequest, testMIB[0].Name)
		req.Variables[0] = gosnmp.SnmpPDU{Name: testMIB[0].Name, Type: gosnmp.OctetString, Value: "attempted write"}
		out := Respond(req, testMIB)
		want := gosnmp.NotWritable
		if version == gosnmp.Version1 {
			want = gosnmp.ReadOnly
		}
		if out.Error != want || out.ErrorIndex != 1 || !reflect.DeepEqual(out.Variables, req.Variables) || testMIB[0].Value != "simulated device" {
			t.Fatalf("SET changed state or returned wrong status: %#v", out)
		}
	}
	if Respond(request(gosnmp.Version2c, gosnmp.GetResponse), testMIB) != nil {
		t.Fatal("unsupported PDU must be dropped")
	}
}

func TestUDPAgentClientAndLifecycle(t *testing.T) {
	// Reserve an ephemeral port long enough to discover an available local
	// address. Configured device ports intentionally disallow the value zero.
	reservation, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	port := reservation.LocalAddr().(*net.UDPAddr).Port
	if err = reservation.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := config.Generate(1, port, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	c.Devices[0].Community = "integration-secret"
	c.Devices[0].Traffic.Pattern = "steady"
	c.Devices[0].Overrides = []config.OIDValue{
		{OID: ".1.3.6.1.4.1.99999.2.0", Type: "counter64", Value: uint64(18446744073709551615)},
		{OID: ".1.3.6.1.4.1.99999.3.0", Type: "string", Value: strings.Repeat("x", 61000)},
	}
	path := filepath.Join(t.TempDir(), "devices.json")
	m, err := New(c, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	client := newUDPClient(t, port, gosnmp.Version2c, c.Devices[0].Community)
	packet, err := client.Get([]string{".1.3.6.1.2.1.1.1.0", ".1.3.6.1.4.1.99999.2.0"})
	if err != nil || packet.Error != gosnmp.NoError || len(packet.Variables) != 2 || packet.Variables[0].Type != gosnmp.OctetString || packet.Variables[1].Value != uint64(18446744073709551615) {
		t.Fatalf("UDP GET failed or Counter64 lost precision: packet=%#v error=%v", packet, err)
	}
	rows, err := client.BulkWalkAll(".1.3.6.1.2.1.1")
	if err != nil || len(rows) < 6 {
		t.Fatalf("UDP BULKWALK system subtree failed: rows=%d error=%v", len(rows), err)
	}
	v1 := newUDPClient(t, port, gosnmp.Version1, c.Devices[0].Community)
	if rows, err := v1.WalkAll(".1.3.6.1.2.1.1"); err != nil || len(rows) < 6 {
		t.Fatalf("UDP v1 WALK failed: rows=%d error=%v", len(rows), err)
	}
	packet, err = client.Set([]gosnmp.SnmpPDU{{Name: ".1.3.6.1.2.1.1.5.0", Type: gosnmp.OctetString, Value: "new name"}})
	if err != nil || packet.Error != gosnmp.NotWritable {
		t.Fatalf("UDP SET must be read-only: packet=%#v error=%v", packet, err)
	}
	packet, err = client.Get([]string{".1.3.6.1.4.1.99999.3.0"})
	if err != nil || packet.Error != gosnmp.TooBig || len(packet.Variables) != 0 {
		t.Fatalf("oversize response must become TooBig: packet=%#v error=%v", packet, err)
	}
	unauthorized := newUDPClient(t, port, gosnmp.Version2c, "wrong-community")
	unauthorized.Timeout = 80 * time.Millisecond
	if _, err := unauthorized.Get([]string{".1.3.6.1.2.1.1.1.0"}); err == nil {
		t.Fatal("incorrect community unexpectedly received a response")
	}
	// Failed reconfiguration must leave the original endpoint usable.
	occupied, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	bad := m.Config()
	second := bad.Devices[0]
	second.ID = "occupied"
	second.Listen = occupied.LocalAddr().String()
	bad.Devices = append(bad.Devices, second)
	if err := m.Apply(bad); err == nil {
		t.Fatal("reconfiguration with an occupied UDP port unexpectedly succeeded")
	}
	if _, err := client.Get([]string{".1.3.6.1.2.1.1.1.0"}); err != nil {
		t.Fatalf("failed apply destroyed original listener: %v", err)
	}
	bad = m.Config()
	bad.Devices[0].Listen = occupied.LocalAddr().String()
	if err := m.Apply(bad); err == nil {
		t.Fatal("moving a device to an occupied UDP port unexpectedly succeeded")
	}
	if m.Config().Devices[0].Listen != c.Devices[0].Listen {
		t.Fatal("failed listen move changed saved runtime configuration")
	}
	if _, err := client.Get([]string{".1.3.6.1.2.1.1.1.0"}); err != nil {
		t.Fatalf("failed listen move destroyed original listener: %v", err)
	}
	if err := m.SetScenario(c.Devices[0].ID, "cpu-spike"); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(path)
	if err != nil || loaded.Devices[0].Scenario != "cpu-spike" || m.Status()[0].Metrics.CPUPercent < 80 {
		t.Fatalf("scenario did not update runtime and disk: config=%#v error=%v", loaded, err)
	}
	if err := m.SetScenario(c.Devices[0].ID, "device-down"); err != nil {
		t.Fatal(err)
	}
	client.Timeout = 80 * time.Millisecond
	if _, err := client.Get([]string{".1.3.6.1.2.1.1.1.0"}); err == nil {
		t.Fatal("device-down scenario unexpectedly responded")
	}
	if err := m.SetScenario(c.Devices[0].ID, "normal"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled(c.Devices[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if m.Status()[0].Running {
		t.Fatal("disabled device reports running")
	}
	if err := m.SetEnabled(c.Devices[0].ID, true); err != nil {
		t.Fatal(err)
	}
	restarted := newUDPClient(t, port, gosnmp.Version2c, c.Devices[0].Community)
	if _, err := restarted.Get([]string{".1.3.6.1.2.1.1.1.0"}); err != nil || !m.Status()[0].Running {
		t.Fatalf("device failed to resume: %v", err)
	}
	m.Close()
	if err := m.Apply(c); err == nil {
		t.Fatal("closed manager accepted configuration")
	}
	if err := m.SetScenario(c.Devices[0].ID, "normal"); err == nil {
		t.Fatal("closed manager accepted scenario mutation")
	}
}

func TestConcurrentUDPQueriesAndReconfiguration(t *testing.T) {
	reservation, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	port := reservation.LocalAddr().(*net.UDPAddr).Port
	_ = reservation.Close()
	c, err := config.Generate(1, port, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	c.Devices[0].LatencyMS = 2
	m, err := New(c, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	const clientCount, rounds = 24, 15
	clients := make([]*gosnmp.GoSNMP, clientCount)
	for i := range clients {
		clients[i] = newUDPClient(t, port, gosnmp.Version2c, c.Devices[0].Community)
	}
	start := make(chan struct{})
	results := make(chan error, clientCount+1)
	for _, client := range clients {
		go func(client *gosnmp.GoSNMP) {
			<-start
			for round := 0; round < rounds; round++ {
				packet, err := client.Get([]string{".1.3.6.1.2.1.1.5.0", ".1.3.6.1.2.1.31.1.1.1.6.1"})
				if err != nil {
					results <- err
					return
				}
				if packet.Error != gosnmp.NoError || len(packet.Variables) != 2 || packet.Variables[1].Type != gosnmp.Counter64 {
					results <- fmt.Errorf("invalid parallel GET response: %#v", packet)
					return
				}
			}
			results <- nil
		}(client)
	}
	go func() {
		<-start
		for round := 0; round < 20; round++ {
			if err := m.Apply(m.Config()); err != nil {
				results <- err
				return
			}
			scenario := "normal"
			if round%2 == 0 {
				scenario = "cpu-spike"
			}
			if err := m.SetScenario(c.Devices[0].ID, scenario); err != nil {
				results <- err
				return
			}
			_ = m.Status()
		}
		results <- nil
	}()
	close(start)
	for i := 0; i < clientCount+1; i++ {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	status := m.Status()[0]
	// A packet may reach the client just before the server records a successful
	// WriteToUDP. Allow that final accounting update to become visible.
	deadline := time.Now().Add(time.Second)
	for status.Responses < clientCount*rounds && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		status = m.Status()[0]
	}
	if status.Requests != clientCount*rounds || status.Responses != clientCount*rounds || status.Errors != 0 || status.Dropped != 0 {
		t.Fatalf("configuration reload reset counters or concurrent queries failed: %#v", status)
	}
}

func newUDPClient(t *testing.T, port int, version gosnmp.SnmpVersion, community string) *gosnmp.GoSNMP {
	t.Helper()
	client := &gosnmp.GoSNMP{Target: "127.0.0.1", Port: uint16(port), Version: version, Community: community, Timeout: time.Second, Retries: 0, MaxRepetitions: 10}
	if err := client.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Conn.Close() })
	return client
}

func TestInvalidApplyAndEmptyScenarioPreserveDevice(t *testing.T) {
	reservation, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	port := reservation.LocalAddr().(*net.UDPAddr).Port
	if err := reservation.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := config.Generate(1, port, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	c.Devices[0].Scenario = "cpu-spike"
	path := filepath.Join(t.TempDir(), "devices.json")
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	m, err := New(c, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	client := newUDPClient(t, port, gosnmp.Version2c, c.Devices[0].Community)
	before := m.Config()
	beforeDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		mutate func(config.Config) error
	}{
		{"NaN CPU", func(c config.Config) error {
			c.Devices[0].CPUPercent = math.NaN()
			return m.Apply(c)
		}},
		{"function override", func(c config.Config) error {
			c.Devices[0].Overrides = []config.OIDValue{{OID: ".1.3.6.1.4.1.99999.1.0", Type: "string", Value: func() {}}}
			return m.Apply(c)
		}},
		{"empty scenario", func(c config.Config) error {
			return m.SetScenario(c.Devices[0].ID, "")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.mutate(m.Config()); err == nil {
				t.Fatal("invalid mutation unexpectedly succeeded")
			}
			if got := m.Config(); !reflect.DeepEqual(got, before) {
				t.Fatalf("invalid mutation changed runtime configuration: got %#v, want %#v", got, before)
			}
			afterDisk, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(afterDisk, beforeDisk) {
				t.Fatalf("invalid mutation changed saved configuration: error=%v", err)
			}
			status := m.Status()
			if len(status) != 1 || !status[0].Running || status[0].Scenario != "cpu-spike" {
				t.Fatalf("invalid mutation changed device state: %#v", status)
			}
			packet, err := client.Get([]string{".1.3.6.1.2.1.1.1.0"})
			if err != nil || packet.Error != gosnmp.NoError || len(packet.Variables) != 1 || packet.Variables[0].Type != gosnmp.OctetString {
				t.Fatalf("original UDP device stopped serving after invalid mutation: packet=%#v error=%v", packet, err)
			}
		})
	}
}

func TestSampleSurvivesOtherDeviceStateAndReload(t *testing.T) {
	a, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, _ := config.Generate(2, 1161, "127.0.0.1")
	port := a.LocalAddr().(*net.UDPAddr).Port
	c.Devices[0].Listen = a.LocalAddr().String()
	c.Devices[1].Listen = b.LocalAddr().String()
	a.Close()
	b.Close()
	dir := t.TempDir()
	c.Devices[0].WalkFile = "sample.walk"
	write := func(value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "sample.walk"), []byte(".1.3.6.1.2.1.1.6.0 = STRING: "+value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("first")
	m, err := New(c, filepath.Join(dir, "lab.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	client := newUDPClient(t, port, gosnmp.Version2c, "public")
	get := func(location string) uint64 {
		t.Helper()
		p, err := client.Get([]string{".1.3.6.1.2.1.1.6.0", ".1.3.6.1.2.1.31.1.1.1.6.1"})
		if err != nil {
			t.Fatal(err)
		}
		if string(p.Variables[0].Value.([]byte)) != location {
			t.Fatal("stale sample")
		}
		return p.Variables[1].Value.(uint64)
	}
	before := get("first")
	if err = m.SetEnabled(c.Devices[1].ID, false); err != nil {
		t.Fatal(err)
	}
	if err = m.Apply(m.Config()); err != nil {
		t.Fatal(err)
	}
	if m.Status()[0].Requests != 1 || get("first") < before {
		t.Fatal("unchanged sample lost counters")
	}
	write("changed")
	if err = m.Apply(m.Config()); err != nil {
		t.Fatal(err)
	}
	get("changed")
}

func TestBulkFitsWireBudgetAndResumes(t *testing.T) {
	listener, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	port := listener.LocalAddr().(*net.UDPAddr).Port
	listener.Close()
	c, _ := config.Generate(1, port, "127.0.0.1")
	for i := 1; i <= 20; i++ {
		c.Devices[0].Overrides = append(c.Devices[0].Overrides, config.OIDValue{OID: testOID(i), Type: "string", Value: strings.Repeat("x", 3020)})
	}
	m, err := New(c, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	client := newUDPClient(t, port, gosnmp.Version2c, "public")
	for _, tc := range []struct{ after, n int }{{0, 19}, {19, 2}} {
		p, err := client.GetBulk([]string{testOID(tc.after)}, 0, 20)
		if err != nil {
			t.Fatal(err)
		}
		if p.Error != gosnmp.NoError || len(p.Variables) != tc.n || p.Variables[0].Name != testOID(tc.after+1) {
			t.Fatalf("after=%d error=%v count=%d", tc.after, p.Error, len(p.Variables))
		}
	}
}

func BenchmarkSingleOID(b *testing.B) {
	for _, interfaces := range []int{4, 128} {
		b.Run(strconv.Itoa(interfaces), func(b *testing.B) {
			c, _ := config.Generate(1, 1161, "127.0.0.1")
			c.Devices[0].Interfaces = interfaces
			m, err := model.New(c.Devices[0], time.Now())
			if err != nil {
				b.Fatal(err)
			}
			req := request(gosnmp.Version2c, gosnmp.GetRequest, ".1.3.6.1.2.1.1.5.0")
			m.View(time.Now())
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				p := respondView(req, m.View(time.Now()))
				if len(p.Variables) != 1 || p.Variables[0].Type != gosnmp.OctetString {
					b.Fatal("missing sysName")
				}
			}
		})
	}
}
