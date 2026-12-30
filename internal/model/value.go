package model

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"

	"github.com/gosnmp/gosnmp"
	"github.com/tffinder/snmp-model-simulator/internal/config"
)

// numericOID validates an OID and returns its canonical dotted spelling.
func numericOID(s string) (string, []uint32, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, ".")
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return "", nil, fmt.Errorf("OID must contain at least two numeric arcs")
	}
	arcs := make([]uint32, len(parts))
	canonical := make([]string, len(parts))
	for i, p := range parts {
		if p == "" {
			return "", nil, fmt.Errorf("OID contains an empty arc")
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				return "", nil, fmt.Errorf("OID arc %q is not decimal", p)
			}
		}
		n, err := strconv.ParseUint(p, 10, 32)
		if err != nil {
			return "", nil, fmt.Errorf("OID arc %q exceeds uint32", p)
		}
		arcs[i] = uint32(n)
		canonical[i] = strconv.FormatUint(n, 10)
	}
	if arcs[0] > 2 || (arcs[0] < 2 && arcs[1] > 39) {
		return "", nil, fmt.Errorf("invalid OID root")
	}
	return "." + strings.Join(canonical, "."), arcs, nil
}

// CompareOID orders OIDs by numeric arcs, as GETNEXT and GETBULK require.
// Malformed inputs have a stable lexical ordering; callers should validate first.
func CompareOID(a, b string) int { return compareOID(a, b) }

func compareOID(a, b string) int {
	left, right := strings.TrimPrefix(a, "."), strings.TrimPrefix(b, ".")
	for left != "" && right != "" {
		x, l, _ := strings.Cut(left, ".")
		y, r, _ := strings.Cut(right, ".")
		if x != y {
			u, e1 := strconv.ParseUint(x, 10, 32)
			v, e2 := strconv.ParseUint(y, 10, 32)
			if e1 != nil || e2 != nil {
				return strings.Compare(a, b)
			}
			if u < v {
				return -1
			}
			if u > v {
				return 1
			}
		}
		left, right = l, r
	}
	return strings.Compare(left, right)
}

func numericText(v any) (string, error) {
	switch n := v.(type) {
	case json.Number:
		return string(n), nil
	case string:
		return strings.TrimSpace(n), nil
	case int:
		return strconv.FormatInt(int64(n), 10), nil
	case int8:
		return strconv.FormatInt(int64(n), 10), nil
	case int16:
		return strconv.FormatInt(int64(n), 10), nil
	case int32:
		return strconv.FormatInt(int64(n), 10), nil
	case int64:
		return strconv.FormatInt(n, 10), nil
	case uint:
		return strconv.FormatUint(uint64(n), 10), nil
	case uint8:
		return strconv.FormatUint(uint64(n), 10), nil
	case uint16:
		return strconv.FormatUint(uint64(n), 10), nil
	case uint32:
		return strconv.FormatUint(uint64(n), 10), nil
	case uint64:
		return strconv.FormatUint(n, 10), nil
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n || math.Abs(n) > 1<<53 {
			return "", fmt.Errorf("number must be an exact integer; encode large values as a decimal string")
		}
		return strconv.FormatFloat(n, 'f', 0, 64), nil
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f || math.Abs(f) > 1<<24 {
			return "", fmt.Errorf("number must be an exact integer")
		}
		return strconv.FormatFloat(f, 'f', 0, 32), nil
	default:
		return "", fmt.Errorf("expected an integer, got %T", v)
	}
}

func parseOverride(v config.OIDValue) (gosnmp.SnmpPDU, error) {
	oid, _, err := numericOID(v.OID)
	if err != nil {
		return gosnmp.SnmpPDU{}, fmt.Errorf("override %q: %w", v.OID, err)
	}
	pdu := gosnmp.SnmpPDU{Name: oid}
	bad := func(err error) (gosnmp.SnmpPDU, error) {
		return gosnmp.SnmpPDU{}, fmt.Errorf("override %s (%s): %w", oid, v.Type, err)
	}
	typ := strings.ToLower(strings.TrimSpace(v.Type))
	switch typ {
	case "integer":
		text, e := numericText(v.Value)
		if e != nil {
			return bad(e)
		}
		n, e := strconv.ParseInt(text, 10, 32)
		if e != nil {
			return bad(fmt.Errorf("value must fit int32: %w", e))
		}
		pdu.Type, pdu.Value = gosnmp.Integer, int(n)
	case "counter32", "gauge32", "timeticks", "counter64":
		text, e := numericText(v.Value)
		if e != nil {
			return bad(e)
		}
		bits := 32
		if typ == "counter64" {
			bits = 64
		}
		n, e := strconv.ParseUint(text, 10, bits)
		if e != nil {
			return bad(fmt.Errorf("value must fit uint%d: %w", bits, e))
		}
		switch typ {
		case "counter32":
			pdu.Type, pdu.Value = gosnmp.Counter32, uint32(n)
		case "gauge32":
			pdu.Type, pdu.Value = gosnmp.Gauge32, uint32(n)
		case "timeticks":
			pdu.Type, pdu.Value = gosnmp.TimeTicks, uint32(n)
		case "counter64":
			pdu.Type, pdu.Value = gosnmp.Counter64, n
		}
	case "string":
		pdu.Type = gosnmp.OctetString
		switch s := v.Value.(type) {
		case string:
			pdu.Value = []byte(s)
		case []byte:
			pdu.Value = append([]byte(nil), s...)
		default:
			return bad(fmt.Errorf("expected string"))
		}
	case "hex":
		pdu.Type = gosnmp.OctetString
		switch s := v.Value.(type) {
		case string:
			b, e := hex.DecodeString(strings.Join(strings.Fields(s), ""))
			if e != nil {
				return bad(fmt.Errorf("invalid hex string: %w", e))
			}
			pdu.Value = b
		case []byte:
			pdu.Value = append([]byte(nil), s...)
		default:
			return bad(fmt.Errorf("expected hex string"))
		}
	case "oid":
		s, ok := v.Value.(string)
		if !ok {
			return bad(fmt.Errorf("expected OID string"))
		}
		canonical, _, e := numericOID(s)
		if e != nil {
			return bad(e)
		}
		pdu.Type, pdu.Value = gosnmp.ObjectIdentifier, canonical
	case "ipaddress":
		s, ok := v.Value.(string)
		if !ok {
			return bad(fmt.Errorf("expected IPv4 string"))
		}
		ip := net.ParseIP(s)
		if ip == nil || ip.To4() == nil {
			return bad(fmt.Errorf("expected IPv4 address"))
		}
		pdu.Type, pdu.Value = gosnmp.IPAddress, ip.To4().String()
	case "null":
		if v.Value != nil {
			return bad(fmt.Errorf("null value must be nil"))
		}
		pdu.Type, pdu.Value = gosnmp.Null, nil
	default:
		return bad(fmt.Errorf("unsupported type"))
	}
	return pdu, nil
}
