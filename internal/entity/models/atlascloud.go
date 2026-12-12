package models

type AtlasCloudModel struct {
	*OpenAIAPICompatibleModel
}

func NewAtlasCloudModel(baseURL map[string]string, urlSuffix URLSuffix) *AtlasCloudModel {
	return &AtlasCloudModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *AtlasCloudModel) Name() string {
	return "atlascloud"
}

func (m *AtlasCloudModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewAtlasCloudModel(baseURL, m.baseModel.URLSuffix)
}
