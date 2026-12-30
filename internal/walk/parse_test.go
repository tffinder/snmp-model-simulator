package walk

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestParseWalkTypes(t *testing.T) {
	input := `# numeric walk exported with snmpwalk -On
.1.3.6.1.2.1.1.1.0 = STRING: "test \"server\""
.1.3.6.1.2.1.1.2.0 = OID: .1.3.6.1.4.1.8072.3.2.10
.1.3.6.1.2.1.1.3.0 = Timeticks: (123456) 0:20:34.56
.1.3.6.1.2.1.2.2.1.8.1 = INTEGER: up(1)
.1.3.6.1.2.1.2.2.1.10.1 = Counter32: 4294967295
.1.3.6.1.2.1.31.1.1.1.6.1 = Counter64: 18446744073709551615
.1.3.6.1.2.1.2.2.1.5.1 = Gauge32: 1000000000
.1.3.6.1.2.1.4.20.1.1.1 = IpAddress: 192.0.2.1
.1.3.6.1.2.1.2.2.1.6.1 = Hex-STRING: 00 11 22
  33 44 ff
.1.3.6.1.4.1.99999.1.0 = Unsigned32: 42
.1.3.6.1.4.1.99999.2.0 = NULL
.1.3.6.1.4.1.99999.3.0 = STRING: Unquoted agent description
.1.3.6.1.4.1.99999.4.0 = No Such Instance currently exists at this OID
`
	values, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	wantTypes := []string{"string", "oid", "timeticks", "integer", "counter32", "counter64", "gauge32", "ipaddress", "hex", "gauge32", "null", "string"}
	if len(values) != len(wantTypes) {
		t.Fatalf("got %d records, want %d", len(values), len(wantTypes))
	}
	for i, kind := range wantTypes {
		if values[i].Type != kind {
			t.Errorf("record %d type %q, want %q", i, values[i].Type, kind)
		}
	}
	if values[0].Value != `test "server"` || values[3].Value != int32(1) || values[4].Value != uint32(math.MaxUint32) || values[5].Value != uint64(math.MaxUint64) {
		t.Fatalf("unexpected typed values: %#v", values)
	}
	if values[8].Value != "00 11 22 33 44 FF" {
		t.Fatalf("multi-line Hex-STRING was not preserved: %#v", values[8])
	}
	encoded, err := json.Marshal(values[5])
	if err != nil || !strings.Contains(string(encoded), "18446744073709551615") {
		t.Fatalf("Counter64 lost precision: %s (%v)", encoded, err)
	}
}

func TestParseSnmprec(t *testing.T) {
	input := "1.3.6.1.1|2|-2147483648\n1.3.6.1.2|4|raw = text|with delimiters  \n1.3.6.1.3|4x|00ff12\n1.3.6.1.4|5|\n1.3.6.1.5|6|1.3.6.1.4.1\n1.3.6.1.6|64|198.51.100.2\n1.3.6.1.7|65|4294967295\n1.3.6.1.8|66|7\n1.3.6.1.9|67|6000\n1.3.6.1.10|70|18446744073709551615\n"
	values, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	want := []any{int32(math.MinInt32), "raw = text|with delimiters  ", "00 FF 12", nil, ".1.3.6.1.4.1", "198.51.100.2", uint32(math.MaxUint32), uint32(7), uint32(6000), uint64(math.MaxUint64)}
	if len(values) != len(want) {
		t.Fatalf("got %d records, want %d", len(values), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(values[i].Value, want[i]) {
			t.Errorf("record %d value %#v, want %#v", i, values[i].Value, want[i])
		}
	}
}

func TestParseRejectsMalformedRecords(t *testing.T) {
	cases := []struct {
		name, input, message string
	}{
		{"symbolic OID", "SNMPv2-MIB::sysDescr.0 = STRING: server", "snmpwalk -On"},
		{"symbolic OID value", ".1.3.6.1 = OID: SNMPv2-SMI::enterprises.9", "snmpwalk -On"},
		{"negative counter", ".1.3.6.1 = Counter32: -1", "invalid counter32"},
		{"overflow counter32", ".1.3.6.1 = Counter32: 4294967296", "invalid counter32"},
		{"overflow counter64", ".1.3.6.1 = Counter64: 18446744073709551616", "invalid counter64"},
		{"overflow integer", ".1.3.6.1 = INTEGER: 2147483648", "invalid integer"},
		{"bad first OID arc", ".3.1.6.1 = INTEGER: 1", "first subidentifier"},
		{"bad second OID arc", ".1.40.6.1 = INTEGER: 1", "second subidentifier"},
		{"missing OID arc", ".1..6.1 = INTEGER: 1", "not numeric"},
		{"bad hex", ".1.3.6.1 = Hex-STRING: 0Z", "invalid hex-string"},
		{"IPv6", ".1.3.6.1 = IpAddress: 2001:db8::1", "IPv4"},
		{"unknown type", ".1.3.6.1 = Opaque: Float: 2.5", "unsupported"},
		{"unknown snmprec tag", "1.3.6.1|128|foo", "unsupported snmprec"},
		{"duplicate OID", ".1.3.6.1 = INTEGER: 1\n1.3.06.1|2|2", "duplicate OID"},
		{"unterminated string", ".1.3.6.1 = STRING: \"broken", "quoted STRING"},
		{"invalid tick", ".1.3.6.1 = Timeticks: (6000", "closing parenthesis"},
		{"bad enum", ".1.3.6.1 = INTEGER: up(1", "enumerated"},
		{"missing type", ".1.3.6.1 = 1", "missing SNMP value type"},
		{"untyped line", "garbage", "expected numeric OID"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tc.input))
			if err == nil || !strings.Contains(err.Error(), tc.message) || !strings.Contains(err.Error(), "line ") {
				t.Fatalf("got %v, want a line-numbered error containing %q", err, tc.message)
			}
		})
	}
}

func TestNoValuesAndReadFailure(t *testing.T) {
	for _, input := range []string{"", "# comment\n", ".1.3.6.1 = No Such Object available on this agent at this OID\nNo more variables left in this MIB View"} {
		if _, err := Parse(strings.NewReader(input)); err == nil || !strings.Contains(err.Error(), "no supported SNMP values") {
			t.Fatalf("expected empty-data error, got %v", err)
		}
	}
	if _, err := Parse(strings.NewReader(strings.Repeat("x", maxLineBytes+1))); err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Fatalf("expected line-length error, got %v", err)
	}
	if _, err := Parse(failingReader{}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected I/O error, got %v", err)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestNetSNMPEmptyString(t *testing.T) {
	v, err := Parse(strings.NewReader(`.1.3.6.1.2.1.1.4.0 = ""`))
	if err != nil || len(v) != 1 || v[0].Type != "string" || v[0].Value != "" {
		t.Fatalf("empty string: %#v, %v", v, err)
	}
}
