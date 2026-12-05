package models

type BF16Model struct {
	*OpenAIAPICompatibleModel
}

func NewBF16Model(baseURL map[string]string, urlSuffix URLSuffix) *BF16Model {
	return &BF16Model{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *BF16Model) Name() string {
	return "bf16"
}

func (m *BF16Model) NewInstance(baseURL map[string]string) ModelDriver {
	return NewBF16Model(baseURL, m.baseModel.URLSuffix)
}
