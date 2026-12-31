package conf

import (
	"encoding/json"
	"os"
	"testing"
)

func TestMetaFieldsStringTemplateRaisesKeywordLimit(t *testing.T) {
	data, err := os.ReadFile("doc_meta_es_mapping.json")
	if err != nil {
		t.Fatal(err)
	}
	var mapping struct {
		Mappings struct {
			Properties struct {
				MetaFields struct {
					DynamicTemplates []map[string]struct {
						MatchMappingType string `json:"match_mapping_type"`
						Mapping          struct {
							Type   string `json:"type"`
							Fields map[string]struct {
								Type        string `json:"type"`
								IgnoreAbove int    `json:"ignore_above"`
							} `json:"fields"`
						} `json:"mapping"`
					} `json:"dynamic_templates"`
				} `json:"meta_fields"`
			} `json:"properties"`
		} `json:"mappings"`
	}
	if err := json.Unmarshal(data, &mapping); err != nil {
		t.Fatal(err)
	}
	for _, entry := range mapping.Mappings.Properties.MetaFields.DynamicTemplates {
		for _, tmpl := range entry {
			if tmpl.MatchMappingType != "string" || tmpl.Mapping.Type != "text" {
				continue
			}
			kw, ok := tmpl.Mapping.Fields["keyword"]
			if ok && kw.Type == "keyword" && kw.IgnoreAbove >= 8191 {
				return
			}
		}
	}
	t.Fatal("meta_fields string dynamic template with keyword ignore_above >= 8191 is missing")
}
