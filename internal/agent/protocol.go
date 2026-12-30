package agent

import (
	"strings"

	"github.com/gosnmp/gosnmp"
	"github.com/tffinder/snmp-model-simulator/internal/model"
)

// Respond implements read-only SNMP operations over a consistent point-in-time MIB view.
func Respond(req *gosnmp.SnmpPacket, values []gosnmp.SnmpPDU) *gosnmp.SnmpPacket {
	return respondView(req, model.StaticView(values))
}

func respondView(req *gosnmp.SnmpPacket, view *model.View) *gosnmp.SnmpPacket {
	out := &gosnmp.SnmpPacket{Version: req.Version, Community: req.Community, PDUType: gosnmp.GetResponse, RequestID: req.RequestID}
	normalize := func(s string) string {
		if strings.HasPrefix(s, ".") {
			return s
		}
		return "." + s
	}
	visible := func(n int) bool { return req.Version != gosnmp.Version1 || view.Type(n) != gosnmp.Counter64 }
	next := func(name string) gosnmp.SnmpPDU {
		name = normalize(name)
		for n := view.Search(name, true); n < view.Len(); n++ {
			if visible(n) {
				return view.At(n)
			}
		}
		return gosnmp.SnmpPDU{Name: name, Type: gosnmp.EndOfMibView}
	}
	if len(req.Variables) > 128 {
		out.Error = gosnmp.TooBig
		return out
	}
	switch req.PDUType {
	case gosnmp.GetRequest:
		for _, q := range req.Variables {
			name := normalize(q.Name)
			n := view.Search(name, false)
			if n < view.Len() && model.CompareOID(view.Name(n), name) == 0 && visible(n) {
				out.Variables = append(out.Variables, view.At(n))
				continue
			}
			kind := gosnmp.NoSuchObject
			if dot := strings.LastIndex(name, "."); dot > 0 {
				for i := view.Search(name[:dot], true); i < view.Len() && strings.HasPrefix(view.Name(i), name[:dot+1]); i++ {
					if visible(i) {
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

// GETBULK may return a shorter prefix. Find the longest prefix fitting the
// wire budget, including BER lengths, OIDs and the community. Other PDUs
// require all their bindings or an explicit tooBig response.
func marshalResponse(response *gosnmp.SnmpPacket, bulk bool) ([]byte, error) {
	const maxBytes = 60000
	vars := response.Variables
	if bulk {
		// Avoid marshaling an arbitrarily large set of sampled strings in one pass.
		remaining := maxBytes
		for j, p := range vars {
			if b, ok := p.Value.([]byte); ok {
				remaining -= len(b)
			}
			if remaining < 0 {
				vars = vars[:j]
				break
			}
		}
	}
	candidate := *response
	candidate.Variables = vars
	if len(vars) > 0 || len(response.Variables) == 0 {
		data, err := candidate.MarshalMsg()
		if err != nil || len(data) <= maxBytes {
			return data, err
		}
		if bulk {
			var best []byte
			for lo, hi := 1, len(vars)-1; lo <= hi; {
				n := (lo + hi) / 2
				candidate.Variables = vars[:n]
				data, err = candidate.MarshalMsg()
				if err != nil {
					return nil, err
				}
				if len(data) <= maxBytes {
					best = data
					lo = n + 1
				} else {
					hi = n - 1
				}
			}
			if best != nil {
				return best, nil
			}
		}
	}
	candidate.Variables = nil
	candidate.Error = gosnmp.TooBig
	candidate.ErrorIndex = 0
	return candidate.MarshalMsg()
}
