package extract

import (
	"strings"
	"testing"
)

func TestExtractOfflineRelations(t *testing.T) {
	text := "Helios is a data platform built by Kestrel Labs. Helios uses Orbit for job scheduling. Orbit is used by Beacon. Tessa Ward works at Kestrel Labs."
	result := ExtractOffline(text)
	got := map[string]bool{}
	for _, rel := range result.Relations {
		got[rel.Source+"|"+rel.Type+"|"+rel.Target] = true
	}
	want := []string{
		"Helios|BUILT|Kestrel Labs",
		"Helios|USES|Orbit",
		"Beacon|USES|Orbit",
		"Tessa Ward|WORKS_AT|Kestrel Labs",
	}
	for _, key := range want {
		if !got[key] {
			t.Errorf("missing relation %s in %v", key, got)
		}
	}
	if result.Method != "offline-rules" {
		t.Errorf("method = %q", result.Method)
	}
	foundOrg := false
	for _, ent := range result.Entities {
		if ent.Name == "Kestrel Labs" && ent.Type == "ORG" {
			foundOrg = true
		}
	}
	if !foundOrg {
		t.Errorf("Kestrel Labs should be typed ORG: %+v", result.Entities)
	}
}

func TestExtractOfflineDedupesAndSplitsClauses(t *testing.T) {
	result := ExtractOffline("Helios uses Orbit, and Sable issues tokens for Helios; Helios uses Orbit.")
	count := 0
	for _, rel := range result.Relations {
		if rel.Source == "Helios" && rel.Type == "USES" && rel.Target == "Orbit" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("expected one deduped Helios USES Orbit relation, got %d", count)
	}
	foundSable := false
	for _, rel := range result.Relations {
		if rel.Source == "Sable" && rel.Type == "ISSUES" && rel.Target == "Helios" {
			foundSable = true
		}
	}
	if !foundSable {
		t.Errorf("expected Sable ISSUES Helios relation: %+v", result.Relations)
	}
}

func TestParseExtractionJSONTable(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantErr   bool
		entities  int
		relations int
		checkRel  string
		checkType string
	}{
		{name: "clean json", raw: `{"entities":[{"name":"Helios","type":"PRODUCT"},{"name":"Orbit","type":"PRODUCT"}],"relations":[{"source":"Helios","type":"uses","target":"Orbit","evidence":"Helios uses Orbit"}]}`, entities: 2, relations: 1, checkRel: "Helios|USES|Orbit"},
		{name: "fenced json", raw: "Here you go:\n```json\n{\"entities\":[{\"name\":\"Mira\"}],\"relations\":[]}\n```", entities: 1, checkType: "entity"},
		{name: "prose around json", raw: `Sure! {"entities":[{"name":" A  B "}],"relations":[]} done`, entities: 1},
		{name: "list root", raw: `[{"name":"Helios","type":"ORG"}]`, entities: 1},
		{name: "dedupe and defaults", raw: `{"entities":[{"name":"Helios"},{"name":"helios"},{"name":""},{"name":123}],"relations":[{"source":" A ","target":"B","type":"depends on"},{"source":"a","target":"b","type":"DEPENDS_ON"},{"source":"X","target":"X"}]}`, entities: 1, relations: 1, checkRel: "A|DEPENDS_ON|B"},
		{name: "no json", raw: `no graph here`, wantErr: true},
		{name: "empty", raw: `   `, wantErr: true},
		{name: "root number", raw: `42`, wantErr: true},
		{name: "bad types skipped", raw: `{"entities":"nope","relations":[{"source":"A"},{"source":1,"target":"B"}]}`, entities: 0, relations: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := ParseExtractionJSON(tc.raw)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(result.Entities) != tc.entities {
				t.Errorf("entities = %d, want %d: %+v", len(result.Entities), tc.entities, result.Entities)
			}
			if len(result.Relations) != tc.relations {
				t.Errorf("relations = %d, want %d: %+v", len(result.Relations), tc.relations, result.Relations)
			}
			if tc.checkRel != "" && len(result.Relations) > 0 {
				rel := result.Relations[0]
				if rel.Source+"|"+rel.Type+"|"+rel.Target != tc.checkRel {
					t.Errorf("relation = %+v, want %s", rel, tc.checkRel)
				}
			}
			if tc.checkType != "" && len(result.Entities) > 0 && result.Entities[0].Type != tc.checkType {
				t.Errorf("type = %q, want %q", result.Entities[0].Type, tc.checkType)
			}
		})
	}
}

func TestExtractEntitiesUnicodeOffsets(t *testing.T) {
	// U+0130 expands under lowercasing, U+2126 and U+FB01 shrink. Mix them
	// before a capitalised entity so any mixed-offset slicing would panic.
	text := strings.Repeat("İ", 5) + " " + strings.Repeat("Ω", 60) + " " + strings.Repeat("ﬁ", 10) + " ǰǰǰǰǰǰǰ ǰǰǰǰ " + "Acme Labs uses Orbit for İstanbul ﬁnance."
	mentions := ExtractEntitiesFromText(text)
	if len(mentions) == 0 {
		t.Fatalf("no entities found")
	}
	for _, item := range mentions {
		if item.start < 0 || item.end > len(text) || item.start >= item.end {
			t.Fatalf("bad span for %q: %d..%d (len %d)", item.name, item.start, item.end, len(text))
		}
		span := text[item.start:item.end]
		if span == "" {
			t.Fatalf("empty span for %q", item.name)
		}
	}
	result := ExtractOffline(text)
	var relation *Relation
	for i := range result.Relations {
		rel := result.Relations[i]
		if rel.Source == "Acme Labs" && rel.Type == "USES" && rel.Target == "Orbit" {
			relation = &result.Relations[i]
			break
		}
	}
	if relation == nil {
		t.Fatalf("missing Acme Labs USES Orbit relation: %+v", result.Relations)
	}
	if relation.Evidence != text {
		t.Fatalf("cue offsets misaligned with unicode text: evidence = %q", relation.Evidence)
	}
}

func TestExtractEntitiesSpanU0130(t *testing.T) {
	// U+0130 expands under strings.ToLower; the span must still slice the
	// original text.
	text := "İstanbul The Acme Labs uses Orbit"
	for _, item := range ExtractEntitiesFromText(text) {
		if text[item.start:item.end] != item.name {
			t.Fatalf("span for %q = %q", item.name, text[item.start:item.end])
		}
	}
}

func TestExtractEntitiesSpanU2126(t *testing.T) {
	// U+2126 (Ohm sign) shrinks under strings.ToLower.
	text := "ΩΩΩ The Acme Labs uses Orbit"
	mentions := ExtractEntitiesFromText(text)
	if len(mentions) == 0 {
		t.Fatalf("no entities found")
	}
	for _, item := range mentions {
		if text[item.start:item.end] != item.name {
			t.Fatalf("span for %q = %q", item.name, text[item.start:item.end])
		}
	}
}
