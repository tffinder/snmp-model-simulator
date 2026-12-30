package config

type Traffic struct {
	Pattern     string  `json:"pattern"`
	Utilization float64 `json:"utilization"`
	Variation   float64 `json:"variation"`
	Seed        int64   `json:"seed"`
}

type OIDValue struct {
	OID   string `json:"oid"`
	Type  string `json:"type"`
	Value any    `json:"value"`
}

type Device struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Profile    string     `json:"profile"`
	Listen     string     `json:"listen"`
	Community  string     `json:"community"`
	Location   string     `json:"location"`
	Contact    string     `json:"contact"`
	Interfaces int        `json:"interfaces"`
	SpeedMbps  uint64     `json:"speed_mbps"`
	Traffic    Traffic    `json:"traffic"`
	CPUPercent float64    `json:"cpu_percent"`
	MemoryMB   uint64     `json:"memory_mb"`
	DiskGB     uint64     `json:"disk_gb"`
	LatencyMS  int        `json:"latency_ms"`
	JitterMS   int        `json:"jitter_ms"`
	DropRate   float64    `json:"drop_rate"`
	Scenario   string     `json:"scenario"`
	Overrides  []OIDValue `json:"overrides,omitempty"`
	WalkFile   string     `json:"walk_file,omitempty"`
	Disabled   bool       `json:"disabled"`
}

type Config struct {
	HTTP    string   `json:"http"`
	Devices []Device `json:"devices"`
}

var Scenarios = []string{"normal", "high-traffic", "cpu-spike", "memory-pressure", "disk-full", "link-down", "flapping", "device-down"}
