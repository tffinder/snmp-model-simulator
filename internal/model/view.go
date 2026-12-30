package model

import (
	"sort"
	"time"

	"github.com/gosnmp/gosnmp"
)

// A View pins one clock reading and one immutable history prefix for the entire
// request. Only selected OIDs invoke their readers; static values are shared.
type View struct {
	values    []gosnmp.SnmpPDU
	model     *Model
	t         float64
	scenario  string
	history   []scenarioChange
	resources Metrics
}

type valueReader func(*View) any

// StaticView adapts an already sorted snapshot to the same query interface.
func StaticView(values []gosnmp.SnmpPDU) *View { return &View{values: values} }

func (m *Model) View(now time.Time) *View {
	m.once.Do(func() { m.index = m.buildIndex() })
	t := m.elapsed(now)
	history := m.history()
	scenario := scenarioAt(history, t)
	return &View{values: m.index, model: m, t: t, history: history, scenario: scenario, resources: m.resources(t, scenario)}
}

func (v *View) Len() int                  { return len(v.values) }
func (v *View) Name(i int) string         { return v.values[i].Name }
func (v *View) Type(i int) gosnmp.Asn1BER { return v.values[i].Type }
func (v *View) Search(oid string, strict bool) int {
	return sort.Search(len(v.values), func(i int) bool {
		cmp := compareOID(v.values[i].Name, oid)
		return cmp > 0 || (!strict && cmp == 0)
	})
}

func (v *View) At(i int) gosnmp.SnmpPDU {
	p := v.values[i]
	switch val := p.Value.(type) {
	case valueReader:
		p.Value = val(v)
	case []byte:
		p.Value = append([]byte(nil), val...)
	}
	return p
}

func (m *Model) Snapshot(now time.Time) []gosnmp.SnmpPDU {
	view := m.View(now)
	result := make([]gosnmp.SnmpPDU, view.Len())
	for i := range result {
		result[i] = view.At(i)
	}
	return result
}

func uptime(v *View) any        { return uint32(wrapCounter(v.t * 100)) }
func cpuPercent(v *View) any    { return int(v.resources.CPUPercent) }
func memoryPercent(v *View) any { return int(v.resources.MemoryPercent) }

func interfaceCounter(index int, out bool, divisor uint64, wide bool) valueReader {
	return func(v *View) any {
		n := v.model.counter(v.t, index, out, v.history) / divisor
		if wide {
			return n
		}
		return uint32(n)
	}
}
func packetTotal(out bool) valueReader {
	return func(v *View) any {
		var total uint64
		for i := 1; i <= v.model.device.Interfaces; i++ {
			total += v.model.counter(v.t, i, out, v.history)
		}
		return uint32(total / 800)
	}
}
