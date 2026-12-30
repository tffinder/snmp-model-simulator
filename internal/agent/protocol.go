package agent

import (
	"sort"
	"strings"

	"github.com/gosnmp/gosnmp"
	"github.com/tffinder/snmp-model-simulator/internal/model"
)

// Respond implements read-only SNMP operations over a consistent point-in-time MIB view.
func Respond(req *gosnmp.SnmpPacket, values []gosnmp.SnmpPDU) *gosnmp.SnmpPacket {
	out := &gosnmp.SnmpPacket{Version: req.Version, Community: req.Community, PDUType: gosnmp.GetResponse, RequestID: req.RequestID}
	if req.Version == gosnmp.Version1 {
		visible := make([]gosnmp.SnmpPDU, 0, len(values))
		for _, v := range values {
			if v.Type != gosnmp.Counter64 {
				visible = append(visible, v)
			}
		}
		values = visible
	}
	normalize := func(s string) string { return "." + strings.TrimPrefix(s, ".") }
	next := func(name string) gosnmp.SnmpPDU {
		name = normalize(name)
		n := sort.Search(len(values), func(i int) bool { return model.CompareOID(values[i].Name, name) > 0 })
		if n == len(values) {
			return gosnmp.SnmpPDU{Name: name, Type: gosnmp.EndOfMibView}
		}
		return values[n]
	}
	if len(req.Variables) > 128 {
		out.Error = gosnmp.TooBig
		return out
	}
	switch req.PDUType {
	case gosnmp.GetRequest:
		for _, q := range req.Variables {
			name := normalize(q.Name)
			n := sort.Search(len(values), func(i int) bool { return model.CompareOID(values[i].Name, name) >= 0 })
			if n < len(values) && model.CompareOID(values[n].Name, name) == 0 {
				out.Variables = append(out.Variables, values[n])
				continue
			}
			kind := gosnmp.NoSuchObject
			if dot := strings.LastIndex(name, "."); dot > 0 {
				prefix := name[:dot] + "."
				for _, v := range values {
					if strings.HasPrefix(v.Name, prefix) {
						kind = gosnmp.NoSuchInstance
						break
					}
				}
			}
			out.Variables = append(out.Variables, gosnmp.SnmpPDU{Name: name, Type: kind})
		}
	case gosnmp.GetNextRequest:
		for _, q := range req.Variables {
			out.Variables = append(out.Variables, next(q.Name))
		}
	case gosnmp.GetBulkRequest:
		if req.Version == gosnmp.Version1 {
			return nil
		}
		n := min(int(req.NonRepeaters), len(req.Variables))
		for _, q := range req.Variables[:n] {
			out.Variables = append(out.Variables, next(q.Name))
		}
		repeat := req.Variables[n:]
		current := make([]string, len(repeat))
		for i, q := range repeat {
			current[i] = q.Name
		}
		for r := uint32(0); r < min(req.MaxRepetitions, uint32(128)); r++ {
			ended := true
			for i := range current {
				if len(out.Variables) >= 512 {
					return out
				}
				v := next(current[i])
				current[i] = v.Name
				out.Variables = append(out.Variables, v)
				if v.Type != gosnmp.EndOfMibView {
					ended = false
				}
			}
			if ended {
				break
			}
		}
	case gosnmp.SetRequest:
		out.Error = gosnmp.NotWritable
		if req.Version == gosnmp.Version1 {
			out.Error = gosnmp.ReadOnly
		}
		if len(req.Variables) > 0 {
			out.ErrorIndex = 1
		}
		out.Variables = req.Variables
	default:
		return nil
	}
	if req.Version == gosnmp.Version1 {
		for i, v := range out.Variables {
			if v.Type == gosnmp.EndOfMibView || v.Type == gosnmp.NoSuchInstance || v.Type == gosnmp.NoSuchObject {
				out.Error = gosnmp.NoSuchName
				out.ErrorIndex = uint8(i + 1)
				out.Variables = req.Variables
				break
			}
		}
	}
	return out
}
