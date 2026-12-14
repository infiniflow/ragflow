package models

type LunomiModel struct {
	*OpenAIAPICompatibleModel
}

func NewLunomiModel(baseURL map[string]string, urlSuffix URLSuffix) *LunomiModel {
	return &LunomiModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *LunomiModel) Name() string {
	return "lunomi"
}

func (m *LunomiModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewLunomiModel(baseURL, m.baseModel.URLSuffix)
}
