package models

type AtlaraModel struct {
	*OpenAIAPICompatibleModel
}

func NewAtlaraModel(baseURL map[string]string, urlSuffix URLSuffix) *AtlaraModel {
	return &AtlaraModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *AtlaraModel) Name() string {
	return "atlara"
}

func (m *AtlaraModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewAtlaraModel(baseURL, m.baseModel.URLSuffix)
}
