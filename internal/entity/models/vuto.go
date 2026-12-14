package models

type VutoModel struct {
	*OpenAIAPICompatibleModel
}

func NewVutoModel(baseURL map[string]string, urlSuffix URLSuffix) *VutoModel {
	return &VutoModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *VutoModel) Name() string {
	return "vuto"
}

func (m *VutoModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewVutoModel(baseURL, m.baseModel.URLSuffix)
}
