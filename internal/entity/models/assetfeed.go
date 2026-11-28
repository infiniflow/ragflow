package models

type AssetFeedModel struct {
	*OpenAIAPICompatibleModel
}

func NewAssetFeedModel(baseURL map[string]string, urlSuffix URLSuffix) *AssetFeedModel {
	return &AssetFeedModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *AssetFeedModel) Name() string {
	return "assetfeed"
}

func (m *AssetFeedModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewAssetFeedModel(baseURL, m.baseModel.URLSuffix)
}
