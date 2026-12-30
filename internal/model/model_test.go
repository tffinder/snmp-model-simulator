package model

import (
	"bytes"
	"math"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
	"github.com/tffinder/snmp-model-simulator/internal/config"
)

func testModel(t *testing.T, profile string) (*Model, time.Time) {
	t.Helper()
	boot := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m, err := New(config.Device{ID: "test", Name: "lab-01", Profile: profile, Listen: "127.0.0.1:1161", Interfaces: 2, SpeedMbps: 1000, MemoryMB: 8192, DiskGB: 100, CPUPercent: 25, Traffic: config.Traffic{Pattern: "steady", Utilization: .25, Variation: .3}}, boot)
	if err != nil {
		t.Fatal(err)
	}
	return m, boot
}
func snapshotMap(m *Model, at time.Time) map[string]gosnmp.SnmpPDU {
	result := map[string]gosnmp.SnmpPDU{}
	for _, p := range m.Snapshot(at) {
		result[p.Name] = p
	}
	return result
}

func TestProfilesHaveSortedUniqueSerializableMIBs(t *testing.T) {
	for _, profile := range Profiles() {
		t.Run(profile.ID, func(t *testing.T) {
			m, boot := testModel(t, profile.ID)
			pdus := m.Snapshot(boot.Add(time.Minute))
			if len(pdus) < 100 {
				t.Fatalf("unexpectedly small MIB: %d", len(pdus))
			}
			for i, p := range pdus {
				if _, _, err := numericOID(p.Name); err != nil {
					t.Fatal(err)
				}
				if i > 0 && CompareOID(pdus[i-1].Name, p.Name) >= 0 {
					t.Fatalf("unsorted/duplicate %s %s", pdus[i-1].Name, p.Name)
				}
			}
			packet := gosnmp.SnmpPacket{Version: gosnmp.Version2c, Community: "public", PDUType: gosnmp.GetResponse, RequestID: 123, Variables: pdus}
			if _, err := packet.MarshalMsg(); err != nil {
				t.Fatalf("MIB did not serialize: %v", err)
			}
			copy := Profiles()
			copy[0].ID = "broken"
			if Profiles()[0].ID == "broken" {
				t.Fatal("Profiles aliases internal storage")
			}
		})
	}
}
func TestCountersDependOnElapsedTimeAndWrap32(t *testing.T) {
	m, boot := testModel(t, "generic-switch")
	oid32 := ".1.3.6.1.2.1.2.2.1.10.1"
	oid64 := ".1.3.6.1.2.1.31.1.1.1.6.1"
	first := snapshotMap(m, boot.Add(time.Second))
	if got := first[oid64].Value.(uint64); got != 31250000 {
		t.Fatalf("counter=%d, want 31250000", got)
	}
	m.Snapshot(boot.Add(500 * time.Millisecond))
	repeat := snapshotMap(m, boot.Add(time.Second))
	if repeat[oid64].Value != first[oid64].Value {
		t.Fatal("query count changes counter")
	}
	later := snapshotMap(m, boot.Add(200*time.Second))
	v64 := later[oid64].Value.(uint64)
	if v64 <= math.MaxUint32 || later[oid32].Value.(uint32) != uint32(v64) {
		t.Fatal("Counter32 should wrap independently of Counter64")
	}
	if got := m.Metrics(boot.Add(time.Second)).InBps; got != 500000000 {
		t.Fatalf("metrics units should be bits/s over both ports: %v", got)
	}
}
func TestScenarioTransitionsPreserveCounterAndStopDownPort(t *testing.T) {
	m, boot := testModel(t, "generic-switch")
	h := []scenarioChange{{0, "normal"}}
	baseline := m.counter(10, 1, false, h)
	m.setScenarioAt("link-down", boot.Add(10*time.Second))
	if got := m.counter(20, 1, false, m.history()); got != baseline {
		t.Fatalf("down interface advanced: %d != %d", got, baseline)
	}
	m.setScenarioAt("normal", boot.Add(20*time.Second))
	if got := m.counter(30, 1, false, m.history()); got != 2*baseline {
		t.Fatalf("recovery lost counter: %d", got)
	}
	m.setScenarioAt("high-traffic", boot.Add(30*time.Second))
	if got := m.counter(31, 1, false, m.history()); got <= m.counter(30, 1, false, m.history()) {
		t.Fatal("scenario reset counter")
	}
	m.setScenarioAt("cpu-spike", boot.Add(40*time.Second))
	if m.Metrics(boot.Add(41*time.Second)).CPUPercent < 90 {
		t.Fatal("CPU spike absent")
	}
	m.setScenarioAt("memory-pressure", boot.Add(50*time.Second))
	if m.Metrics(boot.Add(51*time.Second)).MemoryPercent != 97 {
		t.Fatal("memory pressure absent")
	}
	m.setScenarioAt("disk-full", boot.Add(60*time.Second))
	if m.Metrics(boot.Add(61*time.Second)).DiskPercent != 99 {
		t.Fatal("disk full absent")
	}
}
func TestFlappingIntegralAgreesWithRates(t *testing.T) {
	for _, pattern := range []string{"steady", "sine", "diurnal", "burst"} {
		t.Run(pattern, func(t *testing.T) {
			m, _ := testModel(t, "generic-switch")
			m.device.Traffic.Pattern = pattern
			step := .001
			duration := 201.0
			sum := float64(0)
			for at := step / 2; at < duration; at += step {
				sum += m.currentUtil(at, 1, false, "flapping") * step
			}
			integral := m.primitive(duration, 1, false, "flapping")
			if math.Abs(sum-integral) > .002 {
				t.Fatalf("integral %f != numeric %f", integral, sum)
			}
			history := []scenarioChange{{0, "flapping"}}
			before := m.counter(15, 1, false, history)
			after := m.counter(30, 1, false, history)
			if before != after {
				t.Fatalf("counter advanced in flap down interval %d -> %d", before, after)
			}
		})
	}
}
func TestLargeCapacityStorageAndInterfaceSpeedRemainValid(t *testing.T) {
	m, boot := testModel(t, "windows")
	m.device.SpeedMbps = 1000000
	m.device.MemoryMB = 1048576
	m.device.DiskGB = 1048576
	values := snapshotMap(m, boot.Add(time.Minute))
	if values[".1.3.6.1.2.1.2.2.1.5.1"].Value.(uint32) != math.MaxUint32 {
		t.Fatal("ifSpeed should saturate")
	}
	if values[".1.3.6.1.2.1.31.1.1.1.15.1"].Value.(uint32) != 1000000 {
		t.Fatal("ifHighSpeed missing")
	}
	unit := values[".1.3.6.1.2.1.25.2.3.1.4.3"].Value.(int)
	size := values[".1.3.6.1.2.1.25.2.3.1.5.3"].Value.(int)
	if size > math.MaxInt32 || size <= 0 || uint64(unit)*uint64(size) != m.device.DiskGB*1073741824 {
		t.Fatalf("storage size overflow: unit=%d size=%d", unit, size)
	}
}
func TestConcurrentReadsAndScenarioChanges(t *testing.T) {
	m, boot := testModel(t, "linux")
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				m.Snapshot(boot.Add(time.Duration(j) * time.Second))
				m.Metrics(boot.Add(time.Duration(j) * time.Second))
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 20; j++ {
			m.setScenarioAt("high-traffic", boot.Add(time.Duration(j)*time.Second))
			m.setScenarioAt("normal", boot.Add(time.Duration(j)*time.Second))
		}
	}()
	wg.Wait()
}
func TestOverrideWinsWithoutAliasingSnapshots(t *testing.T) {
	boot := time.Now()
	m, err := New(config.Device{Profile: "linux", Overrides: []config.OIDValue{{OID: "1.3.6.1.2.1.1.5.0", Type: "string", Value: "custom"}}}, boot)
	if err != nil {
		t.Fatal(err)
	}
	oid := ".1.3.6.1.2.1.1.5.0"
	v := snapshotMap(m, boot)
	bytes := v[oid].Value.([]byte)
	if string(bytes) != "custom" {
		t.Fatal("override absent")
	}
	bytes[0] = 'X'
	if string(snapshotMap(m, boot)[oid].Value.([]byte)) != "custom" {
		t.Fatal("caller mutated model override")
	}
}

func TestRawCPUAndProcessTimeContinueAcrossSpikeRecovery(t *testing.T) {
	m, boot := testModel(t, "linux")
	m.setScenarioAt("cpu-spike", boot.Add(10*time.Second))
	m.setScenarioAt("normal", boot.Add(20*time.Second))
	busy10 := m.cpuBusyIntegral(10, m.history())
	busy20 := m.cpuBusyIntegral(20, m.history())
	busy30 := m.cpuBusyIntegral(30, m.history())
	if busy20-busy10 < 9 || busy30-busy20 > 4 {
		t.Fatalf("CPU raw integration ignores scenario: %v %v %v", busy10, busy20, busy30)
	}
	oid := ".1.3.6.1.2.1.25.5.1.1.1.1"
	before := snapshotMap(m, boot.Add(19900*time.Millisecond))[oid].Value.(int)
	after := snapshotMap(m, boot.Add(20100*time.Millisecond))[oid].Value.(int)
	if after < before {
		t.Fatalf("process CPU time decreased after spike recovery: %d > %d", before, after)
	}
}

func TestLastChangePersistsAfterRecovery(t *testing.T) {
	history := []scenarioChange{{0, "normal"}, {10, "link-down"}, {20, "normal"}, {40, "flapping"}, {61, "normal"}}
	for _, test := range []struct{ at, want float64 }{{5, 0}, {15, 10}, {25, 20}, {41, 20}, {46, 45}, {60, 60}, {70, 60}} {
		if got := lastInterfaceChange(test.at, 1, history); got != test.want {
			t.Errorf("at %v lastChange=%v want%v", test.at, got, test.want)
		}
	}
}

func TestCiscoMemoryPoolsMatchMetrics(t *testing.T) {
	for _, mb := range []uint64{8192, 4097, 1048576} {
		m, boot := testModel(t, "cisco-switch")
		m.device.MemoryMB = mb
		for _, scenario := range []string{"normal", "memory-pressure"} {
			m.setScenarioAt(scenario, boot.Add(time.Second))
			at := boot.Add(time.Minute)
			var used, free uint64
			values := snapshotMap(m, at)
			for pool := 1; ; pool++ {
				ix := strconv.Itoa(pool)
				base := ".1.3.6.1.4.1.9.9.48.1.1.1."
				u, ok := values[base+"5."+ix]
				if !ok {
					break
				}
				used += uint64(u.Value.(uint32))
				free += uint64(values[base+"6."+ix].Value.(uint32))
			}
			if used+free != mb<<20 || math.Abs(100*float64(used)/float64(used+free)-m.Metrics(at).MemoryPercent) > .0001 {
				t.Fatalf("%s %d MiB: used=%d free=%d", scenario, mb, used, free)
			}
		}
	}
}

func TestFleetMACsUniqueAndStable(t *testing.T) {
	c, err := config.Generate(10000, 1161, "0.0.0.0")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[[5]byte]string{}
	for _, d := range c.Devices {
		prefix := config.MACPrefix(d.ID)
		if previous := seen[prefix]; previous != "" || prefix[0]&3 != 2 {
			t.Fatalf("invalid MAC: %s and %s share %x", previous, d.ID, prefix)
		}
		seen[prefix] = d.ID
	}
	mac := func(d config.Device, oid string) []byte {
		m, err := New(d, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return snapshotMap(m, time.Now())[oid].Value.([]byte)
	}
	bridge := ".1.3.6.1.2.1.17.1.1.0"
	port := ".1.3.6.1.2.1.2.2.1.6.1"
	a, b := c.Devices[37], c.Devices[123]
	if bytes.Equal(mac(a, bridge), mac(b, bridge)) || bytes.Equal(mac(a, port), mac(b, port)) {
		t.Fatal("repeated device MAC")
	}
	before := mac(a, port)
	a.Traffic.Seed++
	if !bytes.Equal(before, mac(a, port)) {
		t.Fatal("changing traffic seed changed a physical address")
	}
}

func TestViewPinsScenarioAndClock(t *testing.T) {
	m, boot := testModel(t, "linux")
	at := boot.Add(30 * time.Second)
	v := m.View(at)
	m.setScenarioAt("link-down", boot.Add(10*time.Second))
	get := func(view *View, oid string) any { return view.At(view.Search(oid, false)).Value }
	status := ".1.3.6.1.2.1.2.2.1.8.1"
	octets := ".1.3.6.1.2.1.31.1.1.1.6.1"
	if get(v, status) != 1 || get(v, octets) != uint64(937500000) || get(m.View(at), status) != 2 || get(m.View(at), octets) != uint64(312500000) {
		t.Fatal("partial or stale snapshot")
	}
}
