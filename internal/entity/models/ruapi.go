package models

type RuAPIModel struct {
	*OpenAIAPICompatibleModel
}

func NewRuAPIModel(baseURL map[string]string, urlSuffix URLSuffix) *RuAPIModel {
	return &RuAPIModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *RuAPIModel) Name() string {
	return "ruapi"
}

func (m *RuAPIModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewRuAPIModel(baseURL, m.baseModel.URLSuffix)
}
