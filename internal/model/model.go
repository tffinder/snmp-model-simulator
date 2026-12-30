// Package model supplies synthetic, time-based MIB data for SNMP agents.
package model

import (
	"fmt"
	"hash/fnv"
	"math"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"
	"github.com/tffinder/snmp-model-simulator/internal/config"
)

type Profile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	SysObjectID string `json:"sys_object_id"`
}

var profiles = []Profile{
	{"generic-switch", "通用交换机", "Synthetic layer-2 switch: MIB-II, IF-MIB, BRIDGE-MIB, ENTITY-MIB", ".1.3.6.1.4.1.8072.3.2.255"},
	{"generic-router", "通用路由器", "Synthetic router: MIB-II IP forwarding and IF-MIB counters", ".1.3.6.1.4.1.8072.3.2.255"},
	{"cisco-switch", "Cisco 风格交换机", "Synthetic Cisco enterprise CPU/memory subset; not a firmware emulation", ".1.3.6.1.4.1.9.1.1"},
	{"huawei-switch", "Huawei 风格交换机", "Synthetic Huawei enterprise CPU/memory subset; not a firmware emulation", ".1.3.6.1.4.1.2011.2.23.1"},
	{"h3c-switch", "H3C 风格交换机", "Synthetic H3C enterprise CPU/memory subset; not a firmware emulation", ".1.3.6.1.4.1.25506.1.1"},
	{"linux", "Linux 主机", "Synthetic Linux Net-SNMP: HOST-RESOURCES-MIB and UCD-SNMP-MIB", ".1.3.6.1.4.1.8072.3.2.10"},
	{"windows", "Windows 主机", "Synthetic Windows SNMP service: HOST-RESOURCES-MIB", ".1.3.6.1.4.1.311.1.1.3.1.1"},
}

func Profiles() []Profile { return append([]Profile(nil), profiles...) }

type Metrics struct {
	CPUPercent    float64 `json:"cpu_percent"`
	MemoryPercent float64 `json:"memory_percent"`
	DiskPercent   float64 `json:"disk_percent"`
	InBps         float64 `json:"in_bps"`
	OutBps        float64 `json:"out_bps"`
	UptimeSeconds uint64  `json:"uptime_seconds"`
	InterfacesUp  int     `json:"interfaces_up"`
}

type scenarioChange struct {
	at   float64
	name string
}
type Model struct {
	device    config.Device
	profile   Profile
	start     time.Time
	phase     float64
	overrides []gosnmp.SnmpPDU
	mu        sync.RWMutex
	changes   []scenarioChange
	once      sync.Once
	index     []gosnmp.SnmpPDU
}

func New(d config.Device, start time.Time) (*Model, error) {
	var p Profile
	for _, candidate := range profiles {
		if candidate.ID == d.Profile {
			p = candidate
			break
		}
	}
	if p.ID == "" {
		return nil, fmt.Errorf("unknown device profile %q", d.Profile)
	}
	if d.Interfaces == 0 {
		if d.Profile == "linux" || d.Profile == "windows" {
			d.Interfaces = 2
		} else {
			d.Interfaces = 4
		}
	}
	if d.Interfaces < 1 || d.Interfaces > 128 {
		return nil, fmt.Errorf("interfaces must be between 1 and 128")
	}
	if d.SpeedMbps == 0 {
		d.SpeedMbps = 1000
	}
	if d.SpeedMbps > 1000000 {
		return nil, fmt.Errorf("speed_mbps exceeds 1000000")
	}
	if d.MemoryMB == 0 {
		d.MemoryMB = 8192
	}
	if d.MemoryMB > 1048576 {
		return nil, fmt.Errorf("memory_mb exceeds 1048576")
	}
	if d.DiskGB == 0 {
		d.DiskGB = 100
	}
	if d.DiskGB > 1048576 {
		return nil, fmt.Errorf("disk_gb exceeds 1048576")
	}
	if d.Traffic.Pattern == "" {
		d.Traffic.Pattern = "sine"
	}
	switch d.Traffic.Pattern {
	case "steady", "sine", "burst", "diurnal":
	default:
		return nil, fmt.Errorf("unknown traffic pattern %q", d.Traffic.Pattern)
	}
	for _, f := range []float64{d.Traffic.Utilization, d.Traffic.Variation, d.CPUPercent} {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("model values must be finite")
		}
	}
	if d.Traffic.Utilization < 0 || d.Traffic.Utilization > 1 || d.Traffic.Variation < 0 || d.Traffic.Variation > 1 {
		return nil, fmt.Errorf("traffic utilization and variation must be between 0 and 1")
	}
	if d.CPUPercent < 0 || d.CPUPercent > 100 {
		return nil, fmt.Errorf("cpu_percent must be between 0 and 100")
	}
	if d.Scenario == "" {
		d.Scenario = "normal"
	}
	if !validScenario(d.Scenario) {
		return nil, fmt.Errorf("unknown scenario %q", d.Scenario)
	}
	if d.Name == "" {
		d.Name = d.ID
	}
	if d.Name == "" {
		d.Name = d.Profile
	}
	if start.IsZero() {
		start = time.Now()
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(d.ID + "/" + strconv.FormatInt(d.Traffic.Seed, 10)))
	m := &Model{device: d, profile: p, start: start, phase: float64(h.Sum64()%100000) / 100000 * 2 * math.Pi, changes: []scenarioChange{{0, d.Scenario}}}
	for _, v := range d.Overrides {
		pdu, err := parseOverride(v)
		if err != nil {
			return nil, fmt.Errorf("override %s: %w", v.OID, err)
		}
		m.overrides = append(m.overrides, pdu)
	}
	return m, nil
}

func validScenario(s string) bool {
	for _, known := range config.Scenarios {
		if s == known {
			return true
		}
	}
	return false
}

// SetScenario changes future rates without resetting accrued interface counters.
// The manager validates scenario names before calling this method.
func (m *Model) SetScenario(s string) { m.setScenarioAt(s, time.Now()) }
func (m *Model) setScenarioAt(s string, now time.Time) {
	if !validScenario(s) {
		return
	}
	at := math.Max(0, now.Sub(m.start).Seconds())
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.changes[len(m.changes)-1].name == s {
		return
	}
	if at < m.changes[len(m.changes)-1].at {
		at = m.changes[len(m.changes)-1].at
	}
	m.changes = append(m.changes, scenarioChange{at, s})
}
func (m *Model) history() []scenarioChange {
	m.mu.RLock()
	defer m.mu.RUnlock()
	// Existing entries are immutable; readers never see a concurrent append.
	return m.changes[:len(m.changes):len(m.changes)]
}
func scenarioAt(changes []scenarioChange, t float64) string {
	n := sort.Search(len(changes), func(i int) bool { return changes[i].at > t })
	return changes[max(n-1, 0)].name
}
func (m *Model) elapsed(now time.Time) float64 { return math.Max(0, now.Sub(m.start).Seconds()) }
func clamp(v, low, high float64) float64       { return math.Max(low, math.Min(high, v)) }

func (m *Model) Metrics(now time.Time) Metrics {
	t := m.elapsed(now)
	return m.metrics(t, scenarioAt(m.history(), t))
}
func (m *Model) resources(t float64, scenario string) Metrics {
	cpuAmplitude := math.Min(7, math.Min(m.device.CPUPercent, 100-m.device.CPUPercent))
	cpu := m.device.CPUPercent + cpuAmplitude*math.Sin(t/31+m.phase)
	memory := clamp(57+6*math.Sin(t/83+m.phase), 0, 100)
	disk := clamp(63+2*math.Sin(t/3600+m.phase), 0, 100)
	switch scenario {
	case "cpu-spike":
		cpu = clamp(95+3*math.Sin(t/8), 0, 100)
	case "memory-pressure":
		memory = 97
	case "disk-full":
		disk = 99
	}
	return Metrics{CPUPercent: cpu, MemoryPercent: memory, DiskPercent: disk, UptimeSeconds: uint64(t)}
}
func (m *Model) metrics(t float64, scenario string) Metrics {
	result := m.resources(t, scenario)
	for i := 1; i <= m.device.Interfaces; i++ {
		if interfaceUp(scenario, i, t) {
			result.InterfacesUp++
			result.InBps += m.currentUtil(t, i, false, scenario) * float64(m.device.SpeedMbps) * 1e6
			result.OutBps += m.currentUtil(t, i, true, scenario) * float64(m.device.SpeedMbps) * 1e6
		}
	}
	return result
}
func interfaceUp(scenario string, index int, t float64) bool {
	if index != 1 {
		return scenario != "device-down"
	}
	return scenario != "device-down" && scenario != "link-down" && (scenario != "flapping" || math.Mod(t, 30) < 15)
}

// buildIndex runs once per immutable device definition. Dynamic entries hold
// readers evaluated using the request's View instead of a cached sample.
func (m *Model) buildIndex() []gosnmp.SnmpPDU {
	values := make(map[string]gosnmp.SnmpPDU, 200+m.device.Interfaces*40)
	add := func(oid string, kind gosnmp.Asn1BER, v any) {
		values[oid] = gosnmp.SnmpPDU{Name: oid, Type: kind, Value: v}
	}
	text := func(oid, v string) { add(oid, gosnmp.OctetString, []byte(v)) }
	integer := func(oid string, v int) { add(oid, gosnmp.Integer, v) }
	dynamic := func(oid string, kind gosnmp.Asn1BER, f valueReader) { add(oid, kind, f) }
	sys := ".1.3.6.1.2.1.1."
	descr := "SNMP Model Simulator synthetic " + m.device.Profile
	if m.device.Profile == "linux" {
		descr = "Linux " + m.device.Name + " 6.8.0 synthetic x86_64 Net-SNMP simulator"
	}
	if m.device.Profile == "windows" {
		descr = "Hardware: synthetic x64 - Software: Windows Server 2022 SNMP model"
	}
	text(sys+"1.0", descr)
	add(sys+"2.0", gosnmp.ObjectIdentifier, m.profile.SysObjectID)
	dynamic(sys+"3.0", gosnmp.TimeTicks, uptime)
	text(sys+"4.0", m.device.Contact)
	text(sys+"5.0", m.device.Name)
	text(sys+"6.0", m.device.Location)
	services := 2
	if m.device.Profile == "generic-router" {
		services = 6
	}
	if m.isHost() {
		services = 72
	}
	integer(sys+"7.0", services)
	integer(".1.3.6.1.2.1.2.1.0", m.device.Interfaces)
	prefix := config.MACPrefix(m.device.ID)
	mac := append(prefix[:], byte(0))
	for i := 1; i <= m.device.Interfaces; i++ {
		ix := strconv.Itoa(i)
		ifbase := ".1.3.6.1.2.1.2.2.1."
		ifx := ".1.3.6.1.2.1.31.1.1.1."
		name := m.interfaceName(i)
		portMAC := append([]byte(nil), mac...)
		portMAC[5] = byte(i)
		integer(ifbase+"1."+ix, i)
		text(ifbase+"2."+ix, name)
		integer(ifbase+"3."+ix, 6)
		integer(ifbase+"4."+ix, 1500)
		speed := m.device.SpeedMbps * 1000000
		if speed > math.MaxUint32 {
			speed = math.MaxUint32
		}
		add(ifbase+"5."+ix, gosnmp.Gauge32, uint32(speed))
		add(ifbase+"6."+ix, gosnmp.OctetString, portMAC)
		integer(ifbase+"7."+ix, 1)
		dynamic(ifbase+"8."+ix, gosnmp.Integer, func(v *View) any {
			if interfaceUp(v.scenario, i, v.t) {
				return 1
			}
			return 2
		})
		dynamic(ifbase+"9."+ix, gosnmp.TimeTicks, func(v *View) any { return uint32(wrapCounter(lastInterfaceChange(v.t, i, v.history) * 100)) })
		for offset, divisor := range []uint64{1, 800, 16000, 80000000, 800000000} {
			add(ifbase+strconv.Itoa(10+offset)+"."+ix, gosnmp.Counter32, interfaceCounter(i, false, divisor, false))
			add(ifbase+strconv.Itoa(16+offset)+"."+ix, gosnmp.Counter32, interfaceCounter(i, true, divisor, false))
		}
		add(ifbase+"15."+ix, gosnmp.Counter32, uint32(0))
		add(ifbase+"21."+ix, gosnmp.Gauge32, uint32(0))
		add(ifbase+"22."+ix, gosnmp.ObjectIdentifier, ".0.0")
		text(ifx+"1."+ix, name)
		for offset, divisor := range []uint64{32000, 64000} {
			add(ifx+strconv.Itoa(2+offset)+"."+ix, gosnmp.Counter32, interfaceCounter(i, false, divisor, false))
			add(ifx+strconv.Itoa(4+offset)+"."+ix, gosnmp.Counter32, interfaceCounter(i, true, divisor, false))
		}
		for offset, divisor := range []uint64{1, 800, 32000, 64000} {
			add(ifx+strconv.Itoa(6+offset)+"."+ix, gosnmp.Counter64, interfaceCounter(i, false, divisor, true))
			add(ifx+strconv.Itoa(10+offset)+"."+ix, gosnmp.Counter64, interfaceCounter(i, true, divisor, true))
		}
		integer(ifx+"14."+ix, 2)
		add(ifx+"15."+ix, gosnmp.Gauge32, uint32(m.device.SpeedMbps))
		integer(ifx+"16."+ix, 2)
		integer(ifx+"17."+ix, 1)
		text(ifx+"18."+ix, "simulated port "+ix)
		add(ifx+"19."+ix, gosnmp.TimeTicks, uint32(0))
		if !m.isHost() && m.device.Profile != "generic-router" {
			integer(".1.3.6.1.2.1.17.1.4.1.1."+ix, i)
			integer(".1.3.6.1.2.1.17.1.4.1.2."+ix, i)
			add(".1.3.6.1.2.1.17.1.4.1.3."+ix, gosnmp.ObjectIdentifier, ".0.0")
			dynamic(".1.3.6.1.2.1.17.2.15.1.3."+ix, gosnmp.Integer, func(v *View) any {
				if interfaceUp(v.scenario, i, v.t) {
					return 5
				}
				return 1
			})
		}
	}
	forward := 2
	if m.device.Profile == "generic-router" {
		forward = 1
	}
	integer(".1.3.6.1.2.1.4.1.0", forward)
	integer(".1.3.6.1.2.1.4.2.0", 64)
	add(".1.3.6.1.2.1.4.3.0", gosnmp.Counter32, packetTotal(false))
	add(".1.3.6.1.2.1.4.10.0", gosnmp.Counter32, packetTotal(true))
	host, _, _ := net.SplitHostPort(m.device.Listen)
	ip := net.ParseIP(host).To4()
	if ip == nil || ip.IsUnspecified() {
		ip = net.IPv4(192, 0, 2, 1).To4()
	}
	suffix := ip.String()
	ipbase := ".1.3.6.1.2.1.4.20.1."
	add(ipbase+"1."+suffix, gosnmp.IPAddress, suffix)
	integer(ipbase+"2."+suffix, 1)
	add(ipbase+"3."+suffix, gosnmp.IPAddress, "255.255.255.0")
	integer(ipbase+"4."+suffix, 1)
	integer(ipbase+"5."+suffix, 65535)
	if !m.isHost() {
		add(".1.3.6.1.2.1.17.1.1.0", gosnmp.OctetString, mac)
		integer(".1.3.6.1.2.1.17.1.2.0", m.device.Interfaces)
		integer(".1.3.6.1.2.1.17.1.3.0", 2)
	}
	entity := ".1.3.6.1.2.1.47.1.1.1.1."
	text(entity+"2.1", m.profile.Name+" synthetic chassis")
	integer(entity+"4.1", 0)
	integer(entity+"5.1", 3)
	integer(entity+"6.1", -1)
	text(entity+"7.1", m.device.Name)
	text(entity+"10.1", "snmpsim")
	text(entity+"11.1", "SIM-"+m.device.ID)
	text(entity+"12.1", "SNMP Model Simulator")
	text(entity+"13.1", m.device.Profile)
	if m.isHost() {
		m.addHost(values)
	}
	switch m.device.Profile {
	case "cisco-switch":
		dynamic(".1.3.6.1.4.1.9.2.1.57.0", gosnmp.Integer, cpuPercent)
		dynamic(".1.3.6.1.4.1.9.9.109.1.1.1.1.6.1", gosnmp.Integer, cpuPercent)
		// Each pool must fit in Gauge32 even at full utilization. Split the
		// capacity, not the reported ratio, and keep used+free exact per pool.
		const poolSize = uint64(1 << 31)
		for left, pool := m.device.MemoryMB<<20, 1; left > 0; pool++ {
			size := min(poolSize, left)
			left -= size
			ix := strconv.Itoa(pool)
			base := ".1.3.6.1.4.1.9.9.48.1.1.1."
			text(base+"2."+ix, "Processor "+ix)
			used := func(v *View) uint32 { return uint32(float64(size) * v.resources.MemoryPercent / 100) }
			dynamic(base+"5."+ix, gosnmp.Gauge32, func(v *View) any { return used(v) })
			dynamic(base+"6."+ix, gosnmp.Gauge32, func(v *View) any { return uint32(size) - used(v) })
		}
	case "huawei-switch":
		dynamic(".1.3.6.1.4.1.2011.5.25.31.1.1.1.1.5.1", gosnmp.Integer, cpuPercent)
		dynamic(".1.3.6.1.4.1.2011.5.25.31.1.1.1.1.7.1", gosnmp.Integer, memoryPercent)
	case "h3c-switch":
		dynamic(".1.3.6.1.4.1.25506.2.6.1.1.1.1.6.1", gosnmp.Integer, cpuPercent)
		dynamic(".1.3.6.1.4.1.25506.2.6.1.1.1.1.8.1", gosnmp.Integer, memoryPercent)
	}
	for _, pdu := range m.overrides {
		values[pdu.Name] = pdu
	}
	result := make([]gosnmp.SnmpPDU, 0, len(values))
	for _, pdu := range values {
		result = append(result, pdu)
	}
	sort.Slice(result, func(i, j int) bool { return compareOID(result[i].Name, result[j].Name) < 0 })
	return result
}
func (m *Model) isHost() bool { return m.device.Profile == "linux" || m.device.Profile == "windows" }
func (m *Model) interfaceName(i int) string {
	switch m.device.Profile {
	case "linux":
		return "eth" + strconv.Itoa(i-1)
	case "windows":
		return "Ethernet " + strconv.Itoa(i)
	case "cisco-switch":
		return "GigabitEthernet1/0/" + strconv.Itoa(i)
	case "huawei-switch", "h3c-switch":
		return "GigabitEthernet0/0/" + strconv.Itoa(i)
	default:
		return "port" + strconv.Itoa(i)
	}
}

func (m *Model) addHost(v map[string]gosnmp.SnmpPDU) {
	add := func(oid string, kind gosnmp.Asn1BER, value any) {
		v[oid] = gosnmp.SnmpPDU{Name: oid, Type: kind, Value: value}
	}
	integer := func(oid string, value int) { add(oid, gosnmp.Integer, value) }
	text := func(oid, value string) { add(oid, gosnmp.OctetString, []byte(value)) }
	dynamic := func(oid string, kind gosnmp.Asn1BER, f valueReader) { add(oid, kind, f) }
	dynamic(".1.3.6.1.2.1.25.1.1.0", gosnmp.TimeTicks, uptime)
	integer(".1.3.6.1.2.1.25.1.5.0", 2)
	dynamic(".1.3.6.1.2.1.25.1.6.0", gosnmp.Gauge32, func(v *View) any { return uint32(120 + int(v.resources.CPUPercent)) })
	integer(".1.3.6.1.2.1.25.1.7.0", 32768)
	integer(".1.3.6.1.2.1.25.2.2.0", int(m.device.MemoryMB*1024))
	for i := 1; i <= 4; i++ {
		ix := strconv.Itoa(i)
		base := ".1.3.6.1.2.1.25.3.2.1."
		integer(base+"1."+ix, i)
		add(base+"2."+ix, gosnmp.ObjectIdentifier, ".1.3.6.1.2.1.25.3.1.3")
		text(base+"3."+ix, "Synthetic CPU "+ix)
		add(base+"4."+ix, gosnmp.ObjectIdentifier, ".0.0")
		integer(base+"5."+ix, 2)
		add(base+"6."+ix, gosnmp.Counter32, uint32(0))
		add(".1.3.6.1.2.1.25.3.3.1.1."+ix, gosnmp.ObjectIdentifier, ".0.0")
		dynamic(".1.3.6.1.2.1.25.3.3.1.2."+ix, gosnmp.Integer, func(v *View) any { return int(clamp(v.resources.CPUPercent+float64(i-2), 0, 100)) })
	}
	diskName := "/"
	if m.device.Profile == "windows" {
		diskName = "C:\\"
	}
	type storage struct {
		name, kind  string
		bytes, unit uint64
		used        func(Metrics) float64
	}
	stores := []storage{{"Physical memory", "2", m.device.MemoryMB * 1048576, 1024, func(r Metrics) float64 { return r.MemoryPercent }}, {"Virtual memory", "3", m.device.MemoryMB * 2 * 1048576, 4096, func(r Metrics) float64 { return r.MemoryPercent * .6 }}, {diskName, "4", m.device.DiskGB * 1073741824, 4096, func(r Metrics) float64 { return r.DiskPercent }}}
	for i, s := range stores {
		ix := strconv.Itoa(i + 1)
		base := ".1.3.6.1.2.1.25.2.3.1."
		for s.bytes/s.unit > math.MaxInt32 {
			s.unit *= 2
		}
		size := s.bytes / s.unit
		integer(base+"1."+ix, i+1)
		add(base+"2."+ix, gosnmp.ObjectIdentifier, ".1.3.6.1.2.1.25.2.1."+s.kind)
		text(base+"3."+ix, s.name)
		integer(base+"4."+ix, int(s.unit))
		integer(base+"5."+ix, int(size))
		dynamic(base+"6."+ix, gosnmp.Integer, func(v *View) any { return int(float64(size) * s.used(v.resources) / 100) })
		add(base+"7."+ix, gosnmp.Counter32, uint32(0))
	}
	processes := []string{"systemd", "sshd", "snmpd"}
	if m.device.Profile == "windows" {
		processes = []string{"System", "services.exe", "snmp.exe"}
	}
	for i, name := range processes {
		ix := strconv.Itoa(i + 1)
		base := ".1.3.6.1.2.1.25.4.2.1."
		integer(base+"1."+ix, i+1)
		text(base+"2."+ix, name)
		add(base+"3."+ix, gosnmp.ObjectIdentifier, ".0.0")
		text(base+"4."+ix, name)
		text(base+"5."+ix, "")
		integer(base+"6."+ix, 4)
		integer(base+"7."+ix, 1)
		dynamic(".1.3.6.1.2.1.25.5.1.1.1."+ix, gosnmp.Integer, func(v *View) any {
			return int(math.Min(math.MaxInt32, m.cpuBusyIntegral(v.t, v.history)*100/float64(i+1)))
		})
		integer(".1.3.6.1.2.1.25.5.1.1.2."+ix, 32768*(i+1))
	}
	if m.device.Profile != "linux" {
		return
	}
	kb := m.device.MemoryMB * 1024
	integer(".1.3.6.1.4.1.2021.4.3.0", int(kb))
	integer(".1.3.6.1.4.1.2021.4.4.0", int(float64(kb)*.8))
	integer(".1.3.6.1.4.1.2021.4.5.0", int(kb))
	dynamic(".1.3.6.1.4.1.2021.4.6.0", gosnmp.Integer, func(v *View) any { return int(float64(kb) * (100 - v.resources.MemoryPercent) / 100) })
	integer(".1.3.6.1.4.1.2021.4.14.0", int(kb/12))
	integer(".1.3.6.1.4.1.2021.4.15.0", int(kb/8))
	dynamic(".1.3.6.1.4.1.2021.11.9.0", gosnmp.Integer, func(v *View) any { return int(v.resources.CPUPercent * .7) })
	dynamic(".1.3.6.1.4.1.2021.11.10.0", gosnmp.Integer, func(v *View) any { return int(v.resources.CPUPercent * .3) })
	dynamic(".1.3.6.1.4.1.2021.11.11.0", gosnmp.Integer, func(v *View) any { return int(100 - v.resources.CPUPercent) })
	// Raw CPU counters integrate the same CPU utilization exposed by gauges.
	for i, ratio := range []float64{.7, 0, .3, 1} {
		dynamic(".1.3.6.1.4.1.2021.11."+strconv.Itoa(50+i)+".0", gosnmp.Counter32, func(v *View) any {
			busy := m.cpuBusyIntegral(v.t, v.history)
			seconds := busy * ratio
			if i == 3 {
				seconds = v.t - busy
			}
			return uint32(wrapCounter(400 * seconds))
		})
	}
	for i, label := range []string{"Load-1", "Load-5", "Load-15"} {
		ix := strconv.Itoa(i + 1)
		integer(".1.3.6.1.4.1.2021.10.1.1."+ix, i+1)
		text(".1.3.6.1.4.1.2021.10.1.2."+ix, label)
		dynamic(".1.3.6.1.4.1.2021.10.1.3."+ix, gosnmp.OctetString, func(v *View) any { return []byte(fmt.Sprintf("%.2f", v.resources.CPUPercent/25)) })
		dynamic(".1.3.6.1.4.1.2021.10.1.5."+ix, gosnmp.Integer, func(v *View) any { return int(v.resources.CPUPercent / 25 * 100) })
		integer(".1.3.6.1.4.1.2021.10.1.100."+ix, 0)
	}
}
