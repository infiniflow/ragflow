package models

type AtmoRouterModel struct {
	*OpenAIAPICompatibleModel
}

func NewAtmoRouterModel(baseURL map[string]string, urlSuffix URLSuffix) *AtmoRouterModel {
	return &AtmoRouterModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *AtmoRouterModel) Name() string {
	return "atmorouter"
}

func (m *AtmoRouterModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewAtmoRouterModel(baseURL, m.baseModel.URLSuffix)
}
