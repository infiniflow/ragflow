//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package service

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"

	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
)

// EmbeddingModelSimilarityThreshold is the minimum average cosine similarity
// for two embedding models to be treated as interchangeable.
const EmbeddingModelSimilarityThreshold = 0.9

// embeddingSimilarityTitleWeight is the weight of the title vector in the
// title+content mix used when a dataset stores both fields.
const embeddingSimilarityTitleWeight = 0.1

var embeddingHTMLTagRe = regexp.MustCompile(`<[^>]*>`)

// EmbeddingDimensionMismatchError reports that an embedding vector does not
// have the same dimension as the vector it is compared against.
type EmbeddingDimensionMismatchError struct {
	Current   int
	Candidate int
}

func (e *EmbeddingDimensionMismatchError) Error() string {
	return fmt.Sprintf("Embedding failure. The dimension (%d) of given embedding model is different from the original (%d)", e.Candidate, e.Current)
}

// EmbeddingSimilarity summarizes pairwise cosine similarities produced by
// comparing two embedding models (or a model and stored vectors).
type EmbeddingSimilarity struct {
	Sampled   int     `json:"sampled"`
	Valid     int     `json:"valid"`
	AvgCosSim float64 `json:"avg_cos_sim"`
	MinCosSim float64 `json:"min_cos_sim"`
	MaxCosSim float64 `json:"max_cos_sim"`
	MatchMode string  `json:"match_mode"`
}

// EmbeddingVectorPair is one probe text encoded by a candidate model and a
// reference model (or taken from a stored chunk). CandidateTitle is optional.
type EmbeddingVectorPair struct {
	CandidateTitle   []float64
	CandidateContent []float64
	Reference        []float64
}

// Similarity returns the cosine similarity of one pair. Content is the
// baseline when present; title is used alone only when content is absent. When
// both are present it returns the better of content-only and the title+content
// mix. The boolean reports whether the mix won.
func (p EmbeddingVectorPair) Similarity() (float64, bool, error) {
	candidate := p.CandidateContent
	if len(candidate) == 0 && len(p.CandidateTitle) > 0 {
		candidate = p.CandidateTitle
	}
	if len(candidate) == 0 || len(candidate) != len(p.Reference) {
		return 0, false, &EmbeddingDimensionMismatchError{Current: len(p.Reference), Candidate: len(candidate)}
	}

	sim := EmbeddingCosineSimilarity(candidate, p.Reference)
	if len(p.CandidateTitle) > 0 && len(p.CandidateContent) > 0 {
		mixed := MixEmbeddingVectors(p.CandidateTitle, p.CandidateContent, embeddingSimilarityTitleWeight)
		if mixSim := EmbeddingCosineSimilarity(mixed, p.Reference); mixSim > sim {
			return roundEmbeddingFloat(mixSim, 6), true, nil
		}
	}
	return roundEmbeddingFloat(sim, 6), false, nil
}

// CompareEmbeddingVectorPairs aggregates pairwise cosine similarities. A
// dimension mismatch is reported as *EmbeddingDimensionMismatchError.
func CompareEmbeddingVectorPairs(pairs []EmbeddingVectorPair) (EmbeddingSimilarity, error) {
	if len(pairs) == 0 {
		return EmbeddingSimilarity{}, nil
	}
	sims := make([]float64, 0, len(pairs))
	matchMode := "content_only"
	for _, pair := range pairs {
		if len(pair.CandidateTitle) > 0 && len(pair.CandidateContent) > 0 {
			matchMode = "title_and_content"
		}
		sim, _, err := pair.Similarity()
		if err != nil {
			return EmbeddingSimilarity{}, err
		}
		sims = append(sims, sim)
	}
	sort.Float64s(sims)
	var sum float64
	for _, sim := range sims {
		sum += sim
	}
	return EmbeddingSimilarity{
		Sampled:   len(pairs),
		Valid:     len(sims),
		AvgCosSim: roundEmbeddingFloat(sum/float64(len(sims)), 4),
		MinCosSim: roundEmbeddingFloat(sims[0], 4),
		MaxCosSim: roundEmbeddingFloat(sims[len(sims)-1], 4),
		MatchMode: matchMode,
	}, nil
}

// EmbeddingCosineSimilarity returns the cosine similarity of two vectors.
// Vectors of different lengths are treated as unrelated (similarity 0).
func EmbeddingCosineSimilarity(a, b []float64) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// CleanEmbeddingText strips HTML tags before a text is embedded.
func CleanEmbeddingText(text string) string {
	return embeddingHTMLTagRe.ReplaceAllString(text, "")
}

// MixEmbeddingVectors blends a title vector and a content vector with the
// given title weight. A missing side is returned as-is.
func MixEmbeddingVectors(titleVector, contentVector []float64, titleWeight float64) []float64 {
	if len(titleVector) == 0 && len(contentVector) == 0 {
		return nil
	}
	if len(titleVector) == 0 {
		return contentVector
	}
	if len(contentVector) == 0 {
		return titleVector
	}
	mixLength := len(titleVector)
	if len(contentVector) < mixLength {
		mixLength = len(contentVector)
	}
	mixed := make([]float64, mixLength)
	for i := 0; i < mixLength; i++ {
		mixed[i] = titleVector[i]*titleWeight + contentVector[i]*(1-titleWeight)
	}
	return mixed
}

// EncodeEmbeddingTexts strips HTML tags and embeds each text with the model.
func EncodeEmbeddingTexts(ctx context.Context, embeddingModel *modelModule.EmbeddingModel, texts []string) ([][]float64, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	cleaned := make([]string, len(texts))
	for i, text := range texts {
		cleaned[i] = CleanEmbeddingText(text)
	}
	embeddings, err := embeddingModel.Embed(ctx, modelModule.EmbedRequest{Texts: cleaned}, &modelModule.EmbeddingConfig{Dimension: 0}, nil)
	if err != nil {
		return nil, err
	}
	vectors := make([][]float64, len(embeddings))
	for i, embedding := range embeddings {
		vectors[i] = embedding.Embedding
	}
	return vectors, nil
}

// CompareEmbeddingModels embeds the same texts with both models and compares
// the resulting vectors. It is the shared entry point for checking whether
// two embedding models are interchangeable.
func CompareEmbeddingModels(ctx context.Context, candidate, reference *modelModule.EmbeddingModel, texts []string) (EmbeddingSimilarity, error) {
	candidateVectors, err := EncodeEmbeddingTexts(ctx, candidate, texts)
	if err != nil {
		return EmbeddingSimilarity{}, err
	}
	referenceVectors, err := EncodeEmbeddingTexts(ctx, reference, texts)
	if err != nil {
		return EmbeddingSimilarity{}, err
	}
	if len(candidateVectors) != len(texts) || len(referenceVectors) != len(texts) {
		return EmbeddingSimilarity{}, fmt.Errorf("embedding model returned %d/%d vectors for %d texts", len(candidateVectors), len(referenceVectors), len(texts))
	}
	pairs := make([]EmbeddingVectorPair, 0, len(texts))
	for i := range texts {
		pairs = append(pairs, EmbeddingVectorPair{CandidateContent: candidateVectors[i], Reference: referenceVectors[i]})
	}
	return CompareEmbeddingVectorPairs(pairs)
}

// CompareEmbeddingModelRefs resolves two tenant model refs (model IDs or group
// refs) and compares them. The caller supplies the probe texts.
func CompareEmbeddingModelRefs(ctx context.Context, tenantID, candidateRef, referenceRef string, texts []string) (EmbeddingSimilarity, error) {
	authorized := permission.WithTenantID(ctx, tenantID)
	factory := NewModelFactory()
	candidate, err := factory.NewEmbeddingModel(authorized, candidateRef)
	if err != nil {
		return EmbeddingSimilarity{}, err
	}
	reference, err := factory.NewEmbeddingModel(authorized, referenceRef)
	if err != nil {
		return EmbeddingSimilarity{}, err
	}
	return CompareEmbeddingModels(authorized, candidate, reference, texts)
}

// EmbeddingCompatibilityProbeTexts returns the default texts used to compare
// two embedding models when no dataset chunk is available. The samples span
// short queries, documentation-style prose, mixed-language terms, and
// technical/numeric content so one compatible pair is less likely to hide an
// incompatible embedding space.
func EmbeddingCompatibilityProbeTexts() []string {
	return []string{
		"知识库检索会先将文档切分为语义块，再把文本转换成向量。",
		"用户询问订单状态时，系统需要理解问题意图并从帮助文档中找出答案。",
		"Semantic search retrieves relevant passages by cosine similarity.",
		"The embedding service encodes queries and documents into the same vector space.",
		"RAGFlow embedding model dimension and tokenizer configuration.",
		"采购合同第 3.2 条约定：交付延迟超过 15 天时，买方有权解除合同。",
		"参数 max_tokens=128、temperature=0.2，返回结果需要保持稳定的 JSON 结构。",
		"混合文本 mixed-language content 在跨语言检索中也很常见，例如 café、naïve、上海。",
	}
}

// EmbeddingCheckSummaryFromSimilarity adapts the shared comparison result to
// the dataset embedding check response.
func EmbeddingCheckSummaryFromSimilarity(kbID, model string, sim EmbeddingSimilarity) EmbeddingCheckSummary {
	return EmbeddingCheckSummary{
		KbID:      kbID,
		Model:     model,
		Sampled:   sim.Sampled,
		Valid:     sim.Valid,
		AvgCosSim: sim.AvgCosSim,
		MinCosSim: sim.MinCosSim,
		MaxCosSim: sim.MaxCosSim,
		MatchMode: sim.MatchMode,
	}
}

func roundEmbeddingFloat(value float64, places int) float64 {
	shift := math.Pow(10, float64(places))
	return math.Round(value*shift) / shift
}
