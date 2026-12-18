package common

import "strings"

// FilterOrphanRelations removes relation products whose endpoints are not
// present in the compilation result or the existing graph. Entity and relation rows are scoped
// by variant, template, and compile kind so unrelated templates cannot satisfy
// each other's endpoints.
func FilterOrphanRelations(products []Product, existing func(Product, string) bool) []Product {
	entities := make(map[string]struct{}, len(products))
	for _, product := range products {
		if product.Meta == nil || strings.TrimSpace(MetaString(product.Meta, "kind")) != "entity" {
			continue
		}
		name := normalizeRelationEndpoint(MetaString(product.Meta, "name"))
		if name != "" {
			entities[relationScope(product)+"\x00"+name] = struct{}{}
		}
	}

	hasEntity := func(product Product, name string) bool {
		_, ok := entities[relationScope(product)+"\x00"+name]
		return ok || (existing != nil && existing(product, name))
	}
	filtered := make([]Product, 0, len(products))
	for _, product := range products {
		from := normalizeRelationEndpoint(MetaString(product.Meta, "from"))
		to := normalizeRelationEndpoint(MetaString(product.Meta, "to"))
		isRelation := strings.TrimSpace(MetaString(product.Meta, "kind")) == "relation" || (from != "" || to != "")
		if isRelation && (from == "" || to == "" || !hasEntity(product, from) || !hasEntity(product, to)) {
			continue
		}
		filtered = append(filtered, product)
	}
	return filtered
}

func relationScope(product Product) string {
	compileKind := MetaString(product.Meta, "compile_kwd")
	if compileKind == "" {
		compileKind = string(product.Variant)
	}
	template := strings.TrimSpace(product.TemplateID)
	if template == "" {
		template = strings.TrimSpace(product.Kind)
	}
	return string(product.Variant) + "\x00" + template + "\x00" + compileKind
}

func normalizeRelationEndpoint(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

func MetaString(meta map[string]any, key string) string {
	value, _ := meta[key].(string)
	return value
}
