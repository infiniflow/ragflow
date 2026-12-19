package models

type AirubModel struct {
	*OpenAIAPICompatibleModel
}

func NewAirubModel(baseURL map[string]string, urlSuffix URLSuffix) *AirubModel {
	return &AirubModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *AirubModel) Name() string {
	return "airub"
}

func (m *AirubModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewAirubModel(baseURL, m.baseModel.URLSuffix)
}
