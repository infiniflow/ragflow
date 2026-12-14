package models

type BrocodingModel struct {
	*OpenAIAPICompatibleModel
}

func NewBrocodingModel(baseURL map[string]string, urlSuffix URLSuffix) *BrocodingModel {
	return &BrocodingModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *BrocodingModel) Name() string {
	return "brocoding"
}

func (m *BrocodingModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewBrocodingModel(baseURL, m.baseModel.URLSuffix)
}
