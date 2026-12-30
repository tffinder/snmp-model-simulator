package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const MaxBytes = 16 << 20

// Start from defaults before decoding: a supplied cpu_percent of zero means idle.
func (d *Device) UnmarshalJSON(data []byte) error {
	type plain Device
	item := plain{CPUPercent: 25}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(&item); err != nil {
		return err
	}
	*d = Device(item)
	return nil
}

var ProfileIDs = []string{"generic-switch", "generic-router", "cisco-switch", "huawei-switch", "h3c-switch", "linux", "windows"}

func Decode(r io.Reader) (Config, error) {
	var c Config
	data, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return c, err
	}
	if len(data) > MaxBytes {
		return c, fmt.Errorf("configuration exceeds 16 MiB")
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return c, fmt.Errorf("configuration must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("configuration JSON: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return c, fmt.Errorf("configuration must contain one JSON object")
	}
	return c, c.Normalize()
}

func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	return Decode(f)
}

func (c Config) Clone() Config {
	b, _ := json.Marshal(c)
	var out Config
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	_ = dec.Decode(&out)
	return out
}

// MACPrefix reserves the locally administered unicast bits and leaves the
// last octet for the interface index (zero denotes the bridge).
func MACPrefix(id string) [5]byte {
	h := fnv.New64a()
	_, _ = h.Write([]byte(id))
	n := h.Sum64()
	return [5]byte{(byte(n>>32) & 0xfc) | 2, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
}

func (c *Config) Normalize() error {
	if c.HTTP == "" {
		c.HTTP = "127.0.0.1:8080"
	}
	if _, port, err := net.SplitHostPort(c.HTTP); err != nil {
		return fmt.Errorf("http address: %w", err)
	} else if n, e := strconv.Atoi(port); e != nil || n < 1 || n > 65535 {
		return fmt.Errorf("http port must be 1..65535")
	}
	if c.Devices == nil {
		return fmt.Errorf("devices must be an array; use [] to explicitly clear all devices")
	}
	if len(c.Devices) > 10000 {
		return fmt.Errorf("maximum 10000 devices per configuration")
	}
	ids, ports := map[string]bool{}, map[int]string{}
	macs := map[[5]byte]string{}
	for i := range c.Devices {
		d := &c.Devices[i]
		fail := func(s string) error { return fmt.Errorf("device %d (%s): %s", i+1, d.ID, s) }
		if d.ID == "" || strings.ContainsAny(d.ID, "/\\?# \t\r\n") || len(d.ID) > 128 {
			return fail("id must be 1..128 URL-safe characters")
		}
		if ids[d.ID] {
			return fail("duplicate id")
		}
		ids[d.ID] = true
		prefix := MACPrefix(d.ID)
		if owner, ok := macs[prefix]; ok {
			return fail(fmt.Sprintf("generated MAC conflicts with %s; use another device id", owner))
		}
		macs[prefix] = d.ID
		if d.Name == "" {
			d.Name = d.ID
		}
		if !contains(ProfileIDs, d.Profile) {
			return fail("unknown profile: " + d.Profile)
		}
		host, port, err := net.SplitHostPort(d.Listen)
		if err != nil {
			return fail("listen must be IP:port (IPv6 in brackets)")
		}
		if host == "" {
			host = "0.0.0.0"
		}
		ip := net.ParseIP(host)
		if ip == nil {
			return fail("listen host must be a literal IP address")
		}
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return fail("UDP port must be 1..65535")
		}
		d.Listen = net.JoinHostPort(ip.String(), strconv.Itoa(n))
		if previous, exists := ports[n]; exists {
			return fail(fmt.Sprintf("UDP port %d already assigned to %s", n, previous))
		}
		ports[n] = d.ID
		if d.Community == "" {
			d.Community = "public"
		}
		if len(d.Community) > 255 {
			return fail("community exceeds 255 bytes")
		}
		if d.Interfaces == 0 {
			d.Interfaces = 4
		}
		if d.Interfaces < 1 || d.Interfaces > 128 {
			return fail("interfaces must be 1..128")
		}
		if d.SpeedMbps == 0 {
			d.SpeedMbps = 1000
		}
		if d.SpeedMbps > 1000000 {
			return fail("speed_mbps must be <= 1000000")
		}
		if d.MemoryMB == 0 {
			d.MemoryMB = 8192
		}
		if d.MemoryMB > 1048576 {
			return fail("memory_mb must be <= 1048576")
		}
		if d.DiskGB == 0 {
			d.DiskGB = 256
		}
		if d.DiskGB > 1048576 {
			return fail("disk_gb must be <= 1048576")
		}
		if !between(d.CPUPercent, 0, 100) {
			return fail("cpu_percent must be 0..100")
		}
		if d.Traffic.Pattern == "" {
			d.Traffic.Pattern = "sine"
		}
		if !contains([]string{"steady", "sine", "burst", "diurnal"}, d.Traffic.Pattern) {
			return fail("unknown traffic pattern")
		}
		if !between(d.Traffic.Utilization, 0, 1) || !between(d.Traffic.Variation, 0, 1) {
			return fail("traffic utilization/variation must be 0..1")
		}
		if d.Scenario == "" {
			d.Scenario = "normal"
		}
		if !contains(Scenarios, d.Scenario) {
			return fail("unknown scenario")
		}
		if !between(d.DropRate, 0, 1) {
			return fail("drop_rate must be 0..1")
		}
		if d.LatencyMS < 0 || d.LatencyMS > 30000 || d.JitterMS < 0 || d.JitterMS > 30000 {
			return fail("latency_ms/jitter_ms must be 0..30000")
		}
		if len(d.Overrides) > 100000 {
			return fail("maximum 100000 OID overrides")
		}
	}
	return nil
}

func between(v, lo, hi float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= lo && v <= hi
}
func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// StringifyCounters keeps exact 64-bit integer values when JSON is read by
// a browser. Only use on a private copy or on records about to be exported.
func StringifyCounters(records []OIDValue) {
	for i, v := range records {
		if strings.EqualFold(strings.TrimSpace(v.Type), "counter64") && v.Value != nil {
			records[i].Value = fmt.Sprint(v.Value)
		}
	}
}

// Save replaces an existing file atomically; temporary data is never exposed with broad permissions.
func Save(path string, c Config) error {
	if c.Devices == nil {
		return fmt.Errorf("devices must be an array")
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	// The serialized file (including whitespace) must be accepted by Load.
	if len(b) >= MaxBytes {
		b, err = json.Marshal(c)
		if err != nil {
			return err
		}
		if len(b) > MaxBytes {
			return fmt.Errorf("configuration exceeds 16 MiB")
		}
	}
	if len(b) < MaxBytes {
		b = append(b, '\n')
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".snmpsim-*.json")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp, path)
}

func Generate(count, basePort int, bind string) (Config, error) {
	c := Config{HTTP: "127.0.0.1:8080"}
	if count < 1 || count > 10000 || basePort < 1 || basePort > 65535 || count > 65536-basePort {
		return c, fmt.Errorf("count 1..10000 and UDP port range 1..65535 required")
	}
	c.Devices = make([]Device, 0, count)
	for i := 0; i < count; i++ {
		profile := ProfileIDs[i%len(ProfileIDs)]
		c.Devices = append(c.Devices, Device{ID: fmt.Sprintf("device-%04d", i+1), Name: fmt.Sprintf("%s-%03d", profile, i+1), Profile: profile, Listen: net.JoinHostPort(bind, strconv.Itoa(basePort+i)), Community: "public", Location: "Simulation lab", Interfaces: 4, SpeedMbps: 1000, Traffic: Traffic{Pattern: "sine", Utilization: 0.25, Variation: 0.15, Seed: int64(i + 1)}, CPUPercent: 25, MemoryMB: 8192, DiskGB: 256, Scenario: "normal"})
	}
	return c, c.Normalize()
}
