package fsutil

import (
	"encoding/xml"
	"errors"
	"strconv"
	"strings"
)

// VolumePart is one volume of the APFS container that holds a path: the
// volumes of a container share its space, so together they make up the disk
// space in use.
type VolumePart struct {
	Name  string
	Role  string // "System", "Preboot", "Recovery", "VM", "Update", "Data" ..., or "" for a volume without one
	Used  int64  // bytes in use
	Holds bool   // the volume the path itself is on
}

// containerParts finds, in the output of `diskutil apfs list -plist`, the
// container that holds the volume dev ("disk3s5") and returns its volumes.
func containerParts(plist []byte, dev string) ([]VolumePart, error) {
	v, err := parsePlist(plist)
	if err != nil {
		return nil, err
	}
	root, _ := v.(map[string]any)
	containers, _ := root["Containers"].([]any)
	for _, c := range containers {
		cd, _ := c.(map[string]any)
		vols, _ := cd["Volumes"].([]any)
		var parts []VolumePart
		found := false
		for _, vol := range vols {
			vd, _ := vol.(map[string]any)
			p := VolumePart{}
			p.Name, _ = vd["Name"].(string)
			p.Used, _ = vd["CapacityInUse"].(int64)
			if roles, _ := vd["Roles"].([]any); len(roles) > 0 {
				p.Role, _ = roles[0].(string)
			}
			if id, _ := vd["DeviceIdentifier"].(string); id == dev {
				p.Holds, found = true, true
			}
			parts = append(parts, p)
		}
		if found {
			return parts, nil
		}
	}
	return nil, errors.New("the volume " + dev + " is in no APFS container")
}

// parsePlist decodes an XML property list into map[string]any, []any,
// string, int64, float64 and bool values (data and dates become strings).
func parsePlist(b []byte) (any, error) {
	dec := xml.NewDecoder(strings.NewReader(string(b)))
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local != "plist" {
			return plistValue(dec, se)
		}
	}
}

func plistValue(dec *xml.Decoder, se xml.StartElement) (any, error) {
	switch se.Name.Local {
	case "dict":
		m := map[string]any{}
		key := ""
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.EndElement:
				return m, nil
			case xml.StartElement:
				if t.Name.Local == "key" {
					if err := dec.DecodeElement(&key, &t); err != nil {
						return nil, err
					}
					continue
				}
				v, err := plistValue(dec, t)
				if err != nil {
					return nil, err
				}
				m[key] = v
			}
		}
	case "array":
		var a []any
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.EndElement:
				return a, nil
			case xml.StartElement:
				v, err := plistValue(dec, t)
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			}
		}
	case "true", "false":
		return se.Name.Local == "true", dec.Skip()
	}
	var s string
	if err := dec.DecodeElement(&s, &se); err != nil {
		return nil, err
	}
	switch se.Name.Local {
	case "integer":
		return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	case "real":
		return strconv.ParseFloat(strings.TrimSpace(s), 64)
	}
	return s, nil
}
