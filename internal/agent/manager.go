package agent

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gosnmp/gosnmp"
	"github.com/tffinder/snmp-model-simulator/internal/config"
	"github.com/tffinder/snmp-model-simulator/internal/model"
	"github.com/tffinder/snmp-model-simulator/internal/walk"
)

type instance struct {
	config                               config.Device
	imported                             []config.OIDValue
	model                                *model.Model
	scenario                             atomic.Value
	requests, responses, dropped, errors atomic.Uint64
}
type endpoint struct {
	conn    *net.UDPConn
	current atomic.Pointer[instance]
}

type DeviceStatus struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Profile   string        `json:"profile"`
	Listen    string        `json:"listen"`
	Scenario  string        `json:"scenario"`
	Running   bool          `json:"running"`
	Requests  uint64        `json:"requests"`
	Responses uint64        `json:"responses"`
	Dropped   uint64        `json:"dropped"`
	Errors    uint64        `json:"errors"`
	Metrics   model.Metrics `json:"metrics"`
}

type Manager struct {
	mu        sync.RWMutex
	cfg       config.Config
	revision  uint64
	instances map[string]*instance
	endpoints map[string]*endpoint
	path      string
	closed    bool
	done      chan struct{}
	workers   chan struct{}
	wg        sync.WaitGroup
}

func New(c config.Config, path string) (*Manager, error) {
	m := &Manager{revision: rand.Uint64(), instances: map[string]*instance{}, endpoints: map[string]*endpoint{}, path: path, done: make(chan struct{}), workers: make(chan struct{}, 256)}
	if err := m.applyLocked(c, false, true); err != nil {
		return nil, err
	}
	return m, nil
}
func (m *Manager) Config() config.Config { m.mu.RLock(); defer m.mu.RUnlock(); return m.cfg.Clone() }

var ErrConfigChanged = errors.New("configuration changed; reload before saving")

func (m *Manager) etagLocked() string { return fmt.Sprintf("\"config-%x\"", m.revision) }
func (m *Manager) ConfigWithETag() (config.Config, string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.Clone(), m.etagLocked()
}
func (m *Manager) Apply(c config.Config) error { return m.ApplyIfMatch(c, "") }

// Check and commit under the same lock, including changes via the state/scenario APIs.
func (m *Manager) ApplyIfMatch(c config.Config, tag string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if tag != "" && tag != "*" && tag != m.etagLocked() {
		return ErrConfigChanged
	}
	return m.applyLocked(c, true, true)
}
func (m *Manager) applyLocked(c config.Config, persist, reloadSamples bool) error {
	if m.closed {
		return fmt.Errorf("simulator is closed")
	}
	if _, err := json.Marshal(c); err != nil {
		return fmt.Errorf("configuration JSON: %w", err)
	}
	c = c.Clone()
	// Keep numeric uploads and browser round trips semantically identical.
	for i := range c.Devices {
		config.StringifyCounters(c.Devices[i].Overrides)
	}
	if err := c.Normalize(); err != nil {
		return err
	}
	if persist && m.cfg.HTTP != "" && c.HTTP != m.cfg.HTTP {
		return fmt.Errorf("http address changes require a restart")
	}
	instances := map[string]*instance{}
	eps := map[string]*endpoint{}
	created := []*endpoint{}
	rollback := func() {
		for _, e := range created {
			e.conn.Close()
		}
	}
	for _, d := range c.Devices {
		inst := m.instances[d.ID]
		var imported []config.OIDValue
		if d.WalkFile != "" && !reloadSamples && inst != nil {
			imported = inst.imported
		} else if d.WalkFile != "" {
			p := d.WalkFile
			if !filepath.IsAbs(p) && m.path != "" {
				p = filepath.Join(filepath.Dir(m.path), p)
			}
			var err error
			imported, err = walk.ParseFile(p)
			if err != nil {
				rollback()
				return fmt.Errorf("%s walk_file: %w", d.ID, err)
			}
		}
		if inst == nil || !reflect.DeepEqual(inst.config, d) || !reflect.DeepEqual(inst.imported, imported) {
			mc := d
			if len(imported) > 0 {
				mc.Overrides = append(imported[:len(imported):len(imported)], d.Overrides...)
			}
			mdl, err := model.New(mc, time.Now())
			if err != nil {
				rollback()
				return fmt.Errorf("%s: %w", d.ID, err)
			}
			inst = &instance{config: d, model: mdl, imported: imported}
			inst.scenario.Store(d.Scenario)
		}
		instances[d.ID] = inst
		if d.Disabled {
			continue
		}
		ep := m.endpoints[d.Listen]
		if ep == nil {
			addr, err := net.ResolveUDPAddr("udp", d.Listen)
			if err != nil {
				rollback()
				return err
			}
			conn, err := net.ListenUDP("udp", addr)
			if err != nil {
				rollback()
				return fmt.Errorf("%s listen: %w", d.ID, err)
			}
			ep = &endpoint{conn: conn}
			created = append(created, ep)
		}
		eps[d.Listen] = ep
	}
	if persist && m.path != "" {
		if err := config.Save(m.path, c); err != nil {
			rollback()
			return fmt.Errorf("save configuration: %w", err)
		}
	}
	for _, d := range c.Devices {
		if ep := eps[d.Listen]; ep != nil && !d.Disabled {
			ep.current.Store(instances[d.ID])
		}
	}
	for addr, ep := range m.endpoints {
		if eps[addr] == nil {
			ep.conn.Close()
		}
	}
	m.cfg = c
	m.revision++
	m.instances = instances
	m.endpoints = eps
	for _, ep := range created {
		m.wg.Add(1)
		go m.serve(ep)
	}
	return nil
}
func (m *Manager) Status() []DeviceStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]DeviceStatus, 0, len(m.cfg.Devices))
	now := time.Now()
	for _, d := range m.cfg.Devices {
		i := m.instances[d.ID]
		out = append(out, DeviceStatus{ID: d.ID, Name: d.Name, Profile: d.Profile, Listen: d.Listen, Scenario: i.scenario.Load().(string), Running: !d.Disabled, Requests: i.requests.Load(), Responses: i.responses.Load(), Dropped: i.dropped.Load(), Errors: i.errors.Load(), Metrics: i.model.Metrics(now)})
	}
	return out
}
func (m *Manager) SetScenario(id, scenario string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	valid := false
	for _, s := range config.Scenarios {
		if s == scenario {
			valid = true
			break
		}
	}
	if !valid {
		return fmt.Errorf("unknown scenario %q", scenario)
	}
	if m.closed {
		return fmt.Errorf("simulator is closed")
	}
	c := m.cfg.Clone()
	found := false
	for j := range c.Devices {
		if c.Devices[j].ID == id {
			c.Devices[j].Scenario = scenario
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("device not found: %s", id)
	}
	if err := c.Normalize(); err != nil {
		return err
	}
	if m.path != "" {
		if err := config.Save(m.path, c); err != nil {
			return err
		}
	}
	m.instances[id].model.SetScenario(scenario)
	m.instances[id].scenario.Store(scenario)
	m.instances[id].config.Scenario = scenario
	m.cfg = c
	m.revision++
	return nil
}
func (m *Manager) SetEnabled(id string, enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.cfg.Clone()
	for j := range c.Devices {
		if c.Devices[j].ID == id {
			c.Devices[j].Disabled = !enabled
			return m.applyLocked(c, true, false)
		}
	}
	return fmt.Errorf("device not found: %s", id)
}
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.done)
	for _, ep := range m.endpoints {
		ep.conn.Close()
	}
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *Manager) serve(ep *endpoint) {
	defer m.wg.Done()
	buf := make([]byte, 65535)
	for {
		n, peer, err := ep.conn.ReadFromUDP(buf)
		if err != nil {
			if !errors.Is(err, net.ErrClosed) && errors.Is(err, syscall.Errno(10054)) {
				continue
			}
			return
		}
		i := ep.current.Load()
		i.requests.Add(1)
		select {
		case m.workers <- struct{}{}:
		default:
			i.dropped.Add(1)
			continue
		}
		b := append([]byte(nil), buf[:n]...)
		m.wg.Add(1)
		go func() { defer m.wg.Done(); defer func() { <-m.workers }(); m.handle(ep, i, peer, b) }()
	}
}
func (m *Manager) handle(ep *endpoint, i *instance, peer *net.UDPAddr, b []byte) {
	defer func() {
		if recover() != nil {
			i.errors.Add(1)
		}
	}()
	decoder := &gosnmp.GoSNMP{Version: gosnmp.Version2c, Logger: gosnmp.NewLogger(log.New(io.Discard, "", 0))}
	req, err := decoder.SnmpDecodePacket(b)
	if err != nil {
		i.errors.Add(1)
		return
	}
	if (req.Version != gosnmp.Version1 && req.Version != gosnmp.Version2c) || subtle.ConstantTimeCompare([]byte(req.Community), []byte(i.config.Community)) != 1 {
		i.dropped.Add(1)
		return
	}
	if i.scenario.Load().(string) == "device-down" || rand.Float64() < i.config.DropRate {
		i.dropped.Add(1)
		return
	}
	delay := i.config.LatencyMS
	if i.config.JitterMS > 0 {
		delay += rand.IntN(i.config.JitterMS*2+1) - i.config.JitterMS
	}
	if delay > 0 {
		timer := time.NewTimer(time.Duration(delay) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-m.done:
			return
		}
	}
	response := respondView(req, i.model.View(time.Now()))
	if response == nil {
		i.dropped.Add(1)
		return
	}
	data, err := marshalResponse(response, req.PDUType == gosnmp.GetBulkRequest)
	if err != nil {
		i.errors.Add(1)
		return
	}
	if _, err = ep.conn.WriteToUDP(data, peer); err != nil {
		i.errors.Add(1)
	} else {
		i.responses.Add(1)
	}
}
