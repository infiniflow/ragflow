package graph

// KGEntity represents a knowledge graph entity.
type KGEntity struct {
	KBID        string
	Name        string       // name_kwd or entity_kwd
	Type        string       // entity_type_kwd
	PageRank    float64      // rank_flt
	Similarity  float64      // _score
	Description string       // content_with_weight
	NhopEnts    []NhopEntity // n_hop_with_weight (parsed JSON)
}

// NhopEntity represents an N-hop neighbor path.
type NhopEntity struct {
	Path    []string  `json:"path"`
	Weights []float64 `json:"weights"`
}

// KGRelation represents a relation between two entities.
type KGRelation struct {
	KBID        string
	From        string  // from_entity_kwd
	To          string  // to_entity_kwd
	Description string  // content_with_weight
	Sim         float64 // _score
	PageRank    float64 // weight_int or N-hop weight
}

// entityKey identifies a normalized entity name within one knowledge base.
type entityKey struct {
	KBID, Name string
}

// Edge identifies normalized, directed endpoints within one knowledge base.
type Edge struct {
	KBID     string
	From, To string
}

// ScoredEntity is a scored entity ready for output.
type ScoredEntity struct {
	KBID        string
	Entity      string
	Score       float64
	Description string
}

// ScoredRelation is a scored relation ready for output.
type ScoredRelation struct {
	KBID        string
	From        string
	To          string
	Score       float64
	Description string
}

// KGCommunityReport represents a community report.
type KGCommunityReport struct {
	Title    string  // docnm_kwd
	Content  string  // content_with_weight
	Weight   float64 // weight_flt
	Entities string  // entities_kwd
}
