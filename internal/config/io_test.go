package config_test

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tffinder/snmp-model-simulator/internal/config"
)

func TestGeneratePortAndCountBoundaries(t *testing.T) {
	for _, tc := range []struct{ count, port int }{{-1, 1161}, {0, 1161}, {10001, 1161}, {1, -1}, {1, 0}, {1, 65536}, {2, 65535}, {10000, math.MaxInt}} {
		if _, err := config.Generate(tc.count, tc.port, "127.0.0.1"); err == nil {
			t.Errorf("Generate(%d,%d) unexpectedly succeeded", tc.count, tc.port)
		}
	}
	for _, tc := range []struct{ count, port int }{{1, 1}, {1, 65535}, {2, 65534}, {10000, 1161}} {
		c, err := config.Generate(tc.count, tc.port, "127.0.0.1")
		if err != nil || len(c.Devices) != tc.count {
			t.Errorf("Generate(%d,%d): len=%d err=%v", tc.count, tc.port, len(c.Devices), err)
		}
	}
	if _, err := config.Generate(1, 1161, "example.com"); err == nil {
		t.Error("DNS listen host must be rejected")
	}
}

func TestGenerateRejectsPortIntegerOverflow(t *testing.T) {
	// basePort+count-1 overflows an int for this input. Validation must check
	// the port bounds before performing arithmetic on untrusted arguments.
	if _, err := config.Generate(2, math.MaxInt, "127.0.0.1"); err == nil {
		t.Fatal("Generate accepted a port range whose upper bound overflows int")
	}
}

func TestNormalizeInvalidDeviceConfiguration(t *testing.T) {
	base, err := config.Generate(1, 1161, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		edit func(*config.Config)
	}{
		{"empty id", func(c *config.Config) { c.Devices[0].ID = "" }},
		{"invalid HTTP port", func(c *config.Config) { c.HTTP = "127.0.0.1:bad" }},
		{"zero HTTP port", func(c *config.Config) { c.HTTP = "127.0.0.1:0" }},
		{"excess HTTP port", func(c *config.Config) { c.HTTP = "127.0.0.1:65536" }},
		{"path id", func(c *config.Config) { c.Devices[0].ID = "a/b" }},
		{"unknown profile", func(c *config.Config) { c.Devices[0].Profile = "invalid" }},
		{"bad IP", func(c *config.Config) { c.Devices[0].Listen = "host:1161" }},
		{"zero UDP port", func(c *config.Config) { c.Devices[0].Listen = "127.0.0.1:0" }},
		{"overflow UDP port", func(c *config.Config) { c.Devices[0].Listen = "127.0.0.1:65536" }},
		{"negative interfaces", func(c *config.Config) { c.Devices[0].Interfaces = -1 }},
		{"excess interfaces", func(c *config.Config) { c.Devices[0].Interfaces = 129 }},
		{"excess speed", func(c *config.Config) { c.Devices[0].SpeedMbps = 1000001 }},
		{"negative cpu", func(c *config.Config) { c.Devices[0].CPUPercent = -1 }},
		{"excess cpu", func(c *config.Config) { c.Devices[0].CPUPercent = 101 }},
		{"NaN cpu", func(c *config.Config) { c.Devices[0].CPUPercent = math.NaN() }},
		{"infinite utilization", func(c *config.Config) { c.Devices[0].Traffic.Utilization = math.Inf(1) }},
		{"negative variation", func(c *config.Config) { c.Devices[0].Traffic.Variation = -0.1 }},
		{"unknown pattern", func(c *config.Config) { c.Devices[0].Traffic.Pattern = "invalid" }},
		{"unknown scenario", func(c *config.Config) { c.Devices[0].Scenario = "invalid" }},
		{"negative drop rate", func(c *config.Config) { c.Devices[0].DropRate = -0.1 }},
		{"excess drop rate", func(c *config.Config) { c.Devices[0].DropRate = 1.1 }},
		{"negative delay", func(c *config.Config) { c.Devices[0].LatencyMS = -1 }},
		{"excess jitter", func(c *config.Config) { c.Devices[0].JitterMS = 30001 }},
		{"excess memory", func(c *config.Config) { c.Devices[0].MemoryMB = 1048577 }},
		{"excess disk", func(c *config.Config) { c.Devices[0].DiskGB = 1048577 }},
		{"duplicate ID", func(c *config.Config) {
			d := c.Devices[0]
			d.Listen = "127.0.0.1:1162"
			c.Devices = append(c.Devices, d)
		}},
		{"duplicate endpoint", func(c *config.Config) { d := c.Devices[0]; d.ID = "other"; c.Devices = append(c.Devices, d) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := base.Clone()
			tc.edit(&c)
			if err := c.Normalize(); err == nil {
				t.Fatal("invalid configuration unexpectedly accepted")
			}
		})
	}
}

func TestDecodeRequiresOneStrictJSONObject(t *testing.T) {
	for _, input := range []string{"null", "[]", "", "{} {}", "{} trailing", `{"typo":1}`, `{"devices":[{"id":"x","profile":"linux","listen":"127.0.0.1:1161","typo":1}]}`} {
		if _, err := config.Decode(strings.NewReader(input)); err == nil {
			t.Errorf("invalid JSON configuration accepted: %q", input)
		}
	}
	// A limit must reject excess input, rather than hide trailing bytes as EOF.
	if _, err := config.Decode(strings.NewReader("{}" + strings.Repeat(" ", 16<<20) + "trailing")); err == nil {
		t.Error("configuration larger than 16 MiB was silently truncated")
	}
}

func TestSaveOverwriteAndCounter64Precision(t *testing.T) {
	c, err := config.Generate(1, 1161, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	c.Devices[0].Overrides = []config.OIDValue{{OID: ".1.3.6.1.4.1.99999.1.0", Type: "counter64", Value: uint64(math.MaxUint64)}}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	c.Devices[0].Name = "replacement"
	if err := config.Save(path, c); err != nil {
		t.Fatalf("overwriting existing configuration failed: %v", err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Devices[0].Name != "replacement" {
		t.Fatal("configuration replacement did not persist")
	}
	for _, item := range []config.Config{loaded, loaded.Clone()} {
		number, ok := item.Devices[0].Overrides[0].Value.(json.Number)
		if !ok || number.String() != "18446744073709551615" {
			t.Fatalf("Counter64 lost precision: %#v", item.Devices[0].Overrides[0].Value)
		}
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary file leaked: entries=%v err=%v", entries, err)
	}
}

func TestExplicitFleetAndDeviceDefaults(t *testing.T) {
	for _, body := range []string{`{}`, `{"devices":null}`, `{"http":"127.0.0.1:8080"}`} {
		if _, err := config.Decode(strings.NewReader(body)); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
	if c, err := config.Decode(strings.NewReader(`{"devices":[]}`)); err != nil || c.Devices == nil {
		t.Fatalf("explicit empty fleet: %#v %v", c, err)
	}
	c, err := config.Decode(strings.NewReader(`{"devices":[{"id":"a","profile":"linux","listen":"127.0.0.1:1161","cpu_percent":0},{"id":"b","profile":"linux","listen":"127.0.0.1:1162"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Clone().Devices[0].CPUPercent != 0 || c.Devices[1].CPUPercent != 25 {
		t.Fatal("zero and omitted cpu must be distinct")
	}
	for _, host := range []string{"127.0.0.2", "0.0.0.0", "[::1]"} {
		c.Devices[1].Listen = host + ":01161"
		c.Devices[1].Disabled = true
		if err := c.Normalize(); err == nil || !strings.Contains(err.Error(), "1161") {
			t.Fatalf("accepted duplicate port for %s: %v", host, err)
		}
	}
}

func TestSaveSizeLimitKeepsLoadableFile(t *testing.T) {
	c, _ := config.Generate(1, 1161, "127.0.0.1")
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	c.Devices[0].Location += strings.Repeat("x", config.MaxBytes-len(b))
	path := filepath.Join(t.TempDir(), "lab.json")
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	c.Devices[0].Name += "x"
	if err := config.Save(path, c); err == nil {
		t.Fatal("oversize save replaced old configuration")
	}
	saved, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Devices[0].Name == c.Devices[0].Name || saved.Devices[0].Location != c.Devices[0].Location {
		t.Fatal("saved file was not preserved")
	}
}
