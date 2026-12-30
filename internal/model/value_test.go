package model

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/gosnmp/gosnmp"
	"github.com/tffinder/snmp-model-simulator/internal/config"
)

func TestNumericOIDValidationAndOrder(t *testing.T) {
	valid := map[string]string{"1.3.6.01.2": ".1.3.6.1.2", ".2.4294967295.0": ".2.4294967295.0", ".0.39": ".0.39"}
	for in, want := range valid {
		got, _, err := numericOID(in)
		if err != nil || got != want {
			t.Fatalf("numericOID(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", ".", "1", ".3.1", ".1.40", ".0.40", "1..3", "1.3.", "1.-3", "1.+3", "1.3.4294967296", "1.3.x"} {
		if _, _, err := numericOID(in); err == nil {
			t.Errorf("accepted malformed OID %q", in)
		}
	}
	for _, pair := range [][2]string{{".1.3.2", ".1.3.10"}, {".1.3", ".1.3.0"}, {".1.39", ".2.0"}} {
		if CompareOID(pair[0], pair[1]) >= 0 || CompareOID(pair[1], pair[0]) <= 0 {
			t.Errorf("bad numeric order %v", pair)
		}
	}
	if CompareOID("1.03.2", ".1.3.2") != 0 {
		t.Fatal("canonical equality failed")
	}
}

func TestOverrideTypedValues(t *testing.T) {
	tests := []struct {
		typ   string
		value any
		tag   gosnmp.Asn1BER
		want  any
	}{
		{"integer", json.Number("-2147483648"), gosnmp.Integer, int(-2147483648)},
		{"counter32", uint64(math.MaxUint32), gosnmp.Counter32, uint32(math.MaxUint32)},
		{"gauge32", float64(42), gosnmp.Gauge32, uint32(42)},
		{"timeticks", int32(123), gosnmp.TimeTicks, uint32(123)},
		{"counter64", json.Number("18446744073709551615"), gosnmp.Counter64, uint64(math.MaxUint64)},
		{"counter64", "9007199254740993", gosnmp.Counter64, uint64(9007199254740993)},
		{"string", "测试", gosnmp.OctetString, []byte("测试")},
		{"hex", "00 FF 0a", gosnmp.OctetString, []byte{0, 255, 10}},
		{"oid", "1.3.06.1", gosnmp.ObjectIdentifier, ".1.3.6.1"},
		{"ipaddress", "192.0.2.1", gosnmp.IPAddress, "192.0.2.1"},
		{"null", nil, gosnmp.Null, nil},
	}
	for _, tt := range tests {
		t.Run(tt.typ, func(t *testing.T) {
			p, err := parseOverride(config.OIDValue{OID: "1.3.6.1.0", Type: tt.typ, Value: tt.value})
			if err != nil {
				t.Fatal(err)
			}
			if p.Name != ".1.3.6.1.0" || p.Type != tt.tag || !reflect.DeepEqual(p.Value, tt.want) {
				t.Fatalf("got %#v; want type %x, value %#v", p, tt.tag, tt.want)
			}
		})
	}
}

func TestOverrideRejectsLossAndOverflow(t *testing.T) {
	tests := []struct {
		typ   string
		value any
	}{
		{"integer", 2147483648}, {"integer", "-2147483649"}, {"integer", 1.5}, {"integer", true},
		{"counter32", "4294967296"}, {"gauge32", -1}, {"timeticks", math.NaN()},
		{"counter64", math.Inf(1)}, {"counter64", float64(9007199254740994)}, {"counter64", json.Number("18446744073709551616")},
		{"string", 1}, {"hex", "A"}, {"hex", "GG"}, {"oid", "1.40"}, {"ipaddress", "::1"}, {"null", "x"}, {"unknown", nil},
	}
	for _, tt := range tests {
		if _, err := parseOverride(config.OIDValue{OID: ".1.3.6", Type: tt.typ, Value: tt.value}); err == nil {
			t.Errorf("accepted %s=%#v", tt.typ, tt.value)
		}
	}
}
