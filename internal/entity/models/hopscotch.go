package models

type HopscotchModel struct {
	*OpenAIAPICompatibleModel
}

func NewHopscotchModel(baseURL map[string]string, urlSuffix URLSuffix) *HopscotchModel {
	return &HopscotchModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *HopscotchModel) Name() string {
	return "hopscotch"
}

func (m *HopscotchModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewHopscotchModel(baseURL, m.baseModel.URLSuffix)
}
