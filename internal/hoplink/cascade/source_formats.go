package cascade

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

func parseSingBoxSource(data []byte) ([]string, error) {
	var file struct {
		Version int                          `json:"version"`
		Rules   []map[string]json.RawMessage `json:"rules"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	if file.Version < 1 || file.Version > 4 || len(file.Rules) == 0 {
		return nil, fmt.Errorf("unsupported sing-box rule-set version or empty rules")
	}
	var rules []string
	kinds := map[string]string{"domain": "full:", "domain_suffix": "domain:", "domain_keyword": "keyword:", "domain_regex": "regexp:", "ip_cidr": "ip:"}
	for _, entry := range file.Rules {
		for field, raw := range entry {
			prefix, ok := kinds[field]
			if !ok {
				return nil, fmt.Errorf("unsupported sing-box rule field %q", field)
			}
			var values []string
			if err := json.Unmarshal(raw, &values); err != nil {
				return nil, fmt.Errorf("sing-box %s: %w", field, err)
			}
			for _, value := range values {
				if field == "domain_suffix" {
					value = strings.TrimPrefix(value, ".")
				}
				rules = append(rules, prefix+value)
			}
		}
	}
	return canonicalRules(rules)
}

// Read protobuf wire fields directly, avoiding a dependency on the whole Xray
// runtime and avoiding decoding unrelated geosite groups into Go objects.
func protoFields(data []byte, visit func(int, uint64, []byte) error) error {
	for len(data) > 0 {
		key, n := binary.Uvarint(data)
		if n <= 0 || key>>3 == 0 {
			return fmt.Errorf("invalid geosite protobuf tag")
		}
		data = data[n:]
		var value uint64
		var payload []byte
		switch key & 7 {
		case 0:
			value, n = binary.Uvarint(data)
			if n <= 0 {
				return fmt.Errorf("invalid geosite varint")
			}
			data = data[n:]
		case 1:
			if len(data) < 8 {
				return fmt.Errorf("truncated geosite fixed64")
			}
			data = data[8:]
		case 2:
			length, n := binary.Uvarint(data)
			if n <= 0 || length > uint64(len(data)-n) {
				return fmt.Errorf("truncated geosite message")
			}
			data = data[n:]
			payload = data[:int(length)]
			data = data[int(length):]
		case 5:
			if len(data) < 4 {
				return fmt.Errorf("truncated geosite fixed32")
			}
			data = data[4:]
		default:
			return fmt.Errorf("unsupported geosite wire type")
		}
		if err := visit(int(key>>3), value, payload); err != nil {
			return err
		}
	}
	return nil
}

func parseGeositeSource(data []byte) ([]string, error) {
	var rules []string
	found := false
	err := protoFields(data, func(field int, _ uint64, site []byte) error {
		if field != 1 {
			return nil
		}
		var tag string
		if err := protoFields(site, func(f int, _ uint64, b []byte) error {
			if f == 1 {
				tag = string(b)
			}
			return nil
		}); err != nil {
			return err
		}
		if !strings.EqualFold(tag, "category-ru") {
			return nil
		}
		found = true
		return protoFields(site, func(f int, _ uint64, b []byte) error {
			if f != 2 {
				return nil
			}
			var kind uint64
			var value string
			if err := protoFields(b, func(k int, n uint64, s []byte) error {
				if k == 1 {
					kind = n
				}
				if k == 2 {
					value = string(s)
				}
				return nil
			}); err != nil {
				return err
			}
			if value == "" || !utf8.ValidString(value) {
				return fmt.Errorf("invalid geosite domain")
			}
			prefixes := [4]string{"keyword:", "regexp:", "domain:", "full:"}
			if kind >= uint64(len(prefixes)) {
				return fmt.Errorf("unsupported geosite domain type %d", kind)
			}
			rules = append(rules, prefixes[kind]+value)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("geosite category-ru not found; no Direct category imported")
	}
	return canonicalRules(rules)
}
