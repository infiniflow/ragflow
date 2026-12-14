package models

type IteraComputeModel struct {
	*OpenAIAPICompatibleModel
}

func NewIteraComputeModel(baseURL map[string]string, urlSuffix URLSuffix) *IteraComputeModel {
	return &IteraComputeModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *IteraComputeModel) Name() string {
	return "iteracompute"
}

func (m *IteraComputeModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewIteraComputeModel(baseURL, m.baseModel.URLSuffix)
}
