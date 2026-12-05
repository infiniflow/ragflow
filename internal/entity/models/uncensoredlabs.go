package models

type UncensoredLabsModel struct {
	*OpenAIAPICompatibleModel
}

func NewUncensoredLabsModel(baseURL map[string]string, urlSuffix URLSuffix) *UncensoredLabsModel {
	return &UncensoredLabsModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *UncensoredLabsModel) Name() string {
	return "uncensoredlabs"
}

func (m *UncensoredLabsModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewUncensoredLabsModel(baseURL, m.baseModel.URLSuffix)
}
