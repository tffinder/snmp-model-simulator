// Package walk imports numeric Net-SNMP walks and snmpsim .snmprec records.
package walk

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/tffinder/snmp-model-simulator/internal/config"
)

const maxLineBytes = 1 << 20

// Parse reads output produced by snmpwalk -On or numeric snmprec records.
// Numeric values retain their full SNMP integer width. A malformed record
// fails the entire import, rather than silently producing an incomplete model.
func Parse(r io.Reader) ([]config.OIDValue, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), maxLineBytes)
	var records []config.OIDValue
	seen := make(map[string]int)
	lineNo := 0
	hexContinuation := false
	for scanner.Scan() {
		lineNo++
		raw := strings.TrimPrefix(scanner.Text(), "\ufeff")
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if hexContinuation && !strings.ContainsAny(line, "=|") {
			if bytes, err := parseHex(line, false); err == nil {
				previous := records[len(records)-1].Value.(string)
				if previous != "" && bytes != "" {
					previous += " "
				}
				records[len(records)-1].Value = previous + bytes
				continue
			}
		}
		hexContinuation = false
		var record config.OIDValue
		var skip bool
		var err error
		pipe, equal := strings.IndexByte(line, '|'), strings.IndexByte(line, '=')
		if equal >= 0 && (pipe < 0 || equal < pipe) {
			record, skip, err = parseWalkLine(line)
		} else if pipe >= 0 {
			record, err = parseRecordLine(strings.TrimLeft(raw, " \t"))
		} else if isEndMarker(line) {
			continue
		} else {
			err = errors.New("expected numeric OID = TYPE: value, or OID|type|value; export using snmpwalk -On")
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNo, err)
		}
		if skip {
			continue
		}
		if previous, exists := seen[record.OID]; exists {
			return nil, fmt.Errorf("line %d: duplicate OID %s (first seen on line %d)", lineNo, record.OID, previous)
		}
		seen[record.OID] = lineNo
		records = append(records, record)
		hexContinuation = record.Type == "hex"
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("line %d: cannot read input (maximum line length %d bytes): %w", lineNo+1, maxLineBytes, err)
	}
	if len(records) == 0 {
		return nil, errors.New("input contains no supported SNMP values; export a numeric walk using snmpwalk -On")
	}
	return records, nil
}

// ParseFile opens a numeric walk or snmprec file and parses all records.
func ParseFile(path string) ([]config.OIDValue, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	values, err := Parse(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return values, nil
}

func parseWalkLine(line string) (config.OIDValue, bool, error) {
	left, right, _ := strings.Cut(line, "=")
	oid, err := numericOID(strings.TrimSpace(left))
	if err != nil {
		return config.OIDValue{}, false, err
	}
	right = strings.TrimSpace(right)
	if isEndMarker(right) {
		return config.OIDValue{}, true, nil
	}
	if right == `""` {
		return config.OIDValue{OID: oid, Type: "string", Value: ""}, false, nil
	}
	if strings.EqualFold(right, "NULL") {
		return config.OIDValue{OID: oid, Type: "null"}, false, nil
	}
	kind, value, found := strings.Cut(right, ":")
	if !found {
		return config.OIDValue{}, false, errors.New("missing SNMP value type; use snmpwalk -On without -Oq/-Ov")
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	value = strings.TrimSpace(value)
	if kind == "string" {
		if strings.HasPrefix(value, "\"") {
			value, err = strconv.Unquote(value)
			if err != nil {
				return config.OIDValue{}, false, fmt.Errorf("invalid quoted STRING: %w", err)
			}
		}
		return config.OIDValue{OID: oid, Type: "string", Value: value}, false, nil
	}
	if kind == "integer" {
		// Enumerated values are printed as up(1), down(2), and similar.
		if before, after, ok := strings.Cut(value, "("); ok {
			if strings.TrimSpace(before) == "" || !strings.HasSuffix(after, ")") {
				return config.OIDValue{}, false, fmt.Errorf("invalid enumerated INTEGER %q", value)
			}
			value = strings.TrimSuffix(after, ")")
		}
	}
	if kind == "timeticks" && strings.HasPrefix(value, "(") {
		end := strings.IndexByte(value, ')')
		if end < 0 {
			return config.OIDValue{}, false, errors.New("invalid Timeticks: missing closing parenthesis")
		}
		value = value[1:end]
	}
	parsed, err := typedValue(oid, kind, value)
	return parsed, false, err
}

func parseRecordLine(line string) (config.OIDValue, error) {
	fields := strings.SplitN(line, "|", 3)
	if len(fields) != 3 {
		return config.OIDValue{}, errors.New("snmprec record requires OID|type|value")
	}
	oid, err := numericOID(strings.TrimSpace(fields[0]))
	if err != nil {
		return config.OIDValue{}, err
	}
	tag := strings.TrimSpace(fields[1])
	kinds := map[string]string{"2": "integer", "4": "string", "4x": "hex", "5": "null", "6": "oid", "64": "ipaddress", "65": "counter32", "66": "gauge32", "67": "timeticks", "70": "counter64"}
	kind, ok := kinds[tag]
	if !ok {
		return config.OIDValue{}, fmt.Errorf("unsupported snmprec type tag %q", tag)
	}
	if kind == "string" {
		return config.OIDValue{OID: oid, Type: kind, Value: fields[2]}, nil
	}
	return typedValue(oid, kind, strings.TrimSpace(fields[2]))
}

func typedValue(oid, kind, value string) (config.OIDValue, error) {
	record := config.OIDValue{OID: oid}
	var err error
	switch kind {
	case "integer":
		var number int64
		number, err = strconv.ParseInt(value, 10, 32)
		record.Type, record.Value = "integer", int32(number)
	case "counter32", "gauge32", "unsigned32", "timeticks":
		var number uint64
		number, err = strconv.ParseUint(value, 10, 32)
		if kind == "unsigned32" {
			kind = "gauge32"
		}
		record.Type, record.Value = kind, uint32(number)
	case "counter64":
		record.Type = "counter64"
		record.Value, err = strconv.ParseUint(value, 10, 64)
	case "oid", "objectid":
		record.Type = "oid"
		record.Value, err = numericOID(value)
	case "ipaddress":
		record.Type = "ipaddress"
		ip := net.ParseIP(value)
		if ip == nil || ip.To4() == nil || strings.Contains(value, ":") {
			err = errors.New("IpAddress must be an IPv4 address")
		} else {
			record.Value = ip.To4().String()
		}
	case "hex-string", "hex":
		record.Type = "hex"
		record.Value, err = parseHex(value, true)
	case "null":
		record.Type = "null"
		if value != "" && !strings.EqualFold(value, "NULL") {
			err = errors.New("NULL requires an empty value or NULL")
		}
	default:
		err = fmt.Errorf("unsupported SNMP value type %q", kind)
	}
	if err != nil {
		return config.OIDValue{}, fmt.Errorf("invalid %s value %q: %w", kind, value, err)
	}
	return record, nil
}

func numericOID(raw string) (string, error) {
	oid := strings.TrimPrefix(strings.TrimSpace(raw), ".")
	parts := strings.Split(oid, ".")
	if len(parts) < 2 || len(parts) > 128 {
		return "", fmt.Errorf("invalid numeric OID %q (2 to 128 subidentifiers required); export using snmpwalk -On", raw)
	}
	var first uint64
	for index, part := range parts {
		if part == "" || strings.Trim(part, "0123456789") != "" {
			return "", fmt.Errorf("OID %q is not numeric; export using snmpwalk -On", raw)
		}
		number, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return "", fmt.Errorf("OID %q has an out-of-range subidentifier", raw)
		}
		if index == 0 {
			first = number
			if first > 2 {
				return "", fmt.Errorf("OID %q first subidentifier must be 0, 1, or 2", raw)
			}
		}
		if index == 1 && first < 2 && number > 39 {
			return "", fmt.Errorf("OID %q second subidentifier must be at most 39 when first is 0 or 1", raw)
		}
		parts[index] = strconv.FormatUint(number, 10)
	}
	return "." + strings.Join(parts, "."), nil
}

func parseHex(value string, allowEmpty bool) (string, error) {
	compact := strings.Join(strings.Fields(value), "")
	if compact == "" && !allowEmpty {
		return "", errors.New("empty hex continuation")
	}
	bytes, err := hex.DecodeString(compact)
	if err != nil {
		return "", err
	}
	parts := make([]string, len(bytes))
	for index, value := range bytes {
		parts[index] = fmt.Sprintf("%02X", value)
	}
	return strings.Join(parts, " "), nil
}

func isEndMarker(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	return strings.HasPrefix(value, "no such object") || strings.HasPrefix(value, "no such instance") || strings.HasPrefix(value, "no more variables left") || strings.HasPrefix(value, "end of mib") || value == "endofmibview"
}
