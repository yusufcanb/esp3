package eep

import (
	"strings"
	"testing"
)

func TestCatalogSize(t *testing.T) {
	profiles, err := catalog()
	if err != nil {
		t.Fatal(err)
	}
	layouts, fields := 0, 0
	for _, profile := range profiles {
		layouts += len(profile.layouts)
		for _, l := range profile.layouts {
			fields += len(l.Fields)
		}
	}
	if len(profiles) != 57 || layouts != 68 || fields != 211 {
		t.Fatalf("loaded %d profiles, %d layouts, %d fields", len(profiles), layouts, fields)
	}
}

func TestInvalidCatalog(t *testing.T) {
	const base = `<telegrams><telegram rorg="0xF6"><profiles func="0x01"><profile type="0x01"><data><enum shortcut="X" offset="2" size="1"><item value="0" description="Off"/></enum></data></profile></profiles></telegram></telegrams>`
	if _, err := loadCatalog(base); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, from, to string }{
		{"broken XML", "</data>", ""},
		{"bad hex", "0xF6", "0x100"},
		{"unknown format", "0xF6", "0x11"},
		{"empty catalog", base, "<telegrams/>"},
		{"empty profile", "data", "other"},
		{"duplicate profile", "</profile>", `</profile><profile type="0x01"><data/></profile>`},
		{"duplicate selector", "</data>", "</data><data/>"},
		{"empty layout", "<data>", `<data/><data direction="1">`},
		{"negative offset", `offset="2"`, `offset="-1"`},
		{"past payload", `offset="2"`, `offset="8"`},
		{"zero width", `size="1"`, `size="0"`},
		{"unknown kind", "enum", "sensor"},
		{"bad item", `value="0"`, `value="2"`},
		{"bad range", "</enum>", `<rangeitem start="1" end="0"/></enum>`},
		{"empty enum", `<item value="0" description="Off"/>`, ""},
		{"bad numeric scale", "enum", "value"},
		{"missing command field", "<data>", `<data command="1">`},
		{"command out of bounds", "<data>", `<command shortcut="CMD" offset="8" size="1"/><data command="1">`},
		{"overlapping command", "<data>", `<command shortcut="CMD" offset="2" size="1"/><data command="1">`},
		{"overlap", "</data>", `<enum shortcut="Y" offset="2" size="1"><item value="1"/></enum></data>`},
		{"bad status", "</data>", `<status shortcut="B" size="2" offset="0"/></data>`},
	} {
		t.Run(test.name, func(t *testing.T) {
			bad := strings.ReplaceAll(base, test.from, test.to)
			if _, err := loadCatalog(bad); err == nil {
				t.Fatal("accepted invalid catalog")
			}
		})
	}
}
