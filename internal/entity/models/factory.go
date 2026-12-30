//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package models

import (
	"strings"
)

// ModelFactory creates ModelDriver instances based on provider name
type ModelFactory struct {
}

// NewModelFactory creates a new ModelFactory
func NewModelFactory() *ModelFactory {
	return &ModelFactory{}
}

func newLocalOCRDriver(provider string, urls map[string]string, suffix URLSuffix) ModelDriver {
	switch provider {
	case "deepdoc":
		return NewDeepDocModel(urls, suffix)
	case "xiaomiocr":
		return newXiaomiOCRModel(urls, suffix)
	case "ovisocr3":
		return newOvisOCR3Model(urls, suffix)
	}
	return nil
}

// modelDriverConstructor builds the driver of one provider.
type modelDriverConstructor func(baseURL map[string]string, urlSuffix URLSuffix) ModelDriver

// driverOf adapts a driver's constructor, which returns the driver's own type,
// to a modelDriverConstructor.
func driverOf[T ModelDriver](newDriver func(map[string]string, URLSuffix) T) modelDriverConstructor {
	return func(baseURL map[string]string, urlSuffix URLSuffix) ModelDriver {
		return newDriver(baseURL, urlSuffix)
	}
}

// modelDriverConstructors maps a provider name, in lower case, to the
// constructor of its driver. Adding a provider is one more entry here.
var modelDriverConstructors = map[string]modelDriverConstructor{
	"anthropic":             driverOf(NewAnthropicModel),
	"zhipu-ai":              driverOf(NewZhipuAIModel),
	"deepseek":              driverOf(NewDeepSeekModel),
	"moonshot":              driverOf(NewMoonshotModel),
	"minimax":               driverOf(NewMinimaxModel),
	"giteeai":               driverOf(NewGiteeModel),
	"siliconflow":           driverOf(NewSiliconflowModel),
	"gemini":                driverOf(NewGoogleModel),
	"tongyi-qianwen":        driverOf(NewAliyunModel),
	"volcengine":            driverOf(NewVolcEngine),
	"vllm":                  driverOf(NewVllmModel),
	"openai-api-compatible": driverOf(NewOpenAIAPICompatibleModel),
	// Not chat-completions-shaped: this provider speaks TypeSafe System One,
	// where one request carries many questions and the answer is a labelled
	// verdict per question rather than a message.
	"systemone":         driverOf(NewSystemOneModel),
	"mws":               driverOf(NewMWSModel),
	"xai":               driverOf(NewXAIModel),
	"hubris":            driverOf(NewHubrisModel),
	"lm-studio":         driverOf(NewLmStudioModel),
	"llmman":            driverOf(NewLlmmanModel),
	"ollama":            driverOf(NewOllamaModel),
	"openai":            driverOf(NewOpenAIModel),
	"groq":              driverOf(NewGroqModel),
	"azure-openai":      driverOf(NewAzureOpenAIModel),
	"nvidia":            driverOf(NewNvidiaModel),
	"openrouter":        driverOf(NewOpenRouterModel),
	"huggingface":       driverOf(NewHuggingFaceModel),
	"baiduyiyan":        driverOf(NewBaiduModel),
	"cheaper inference": driverOf(NewCheaperInferenceModel),
	"cohere":            driverOf(NewCoHereModel),
	"aimlapi.com":       driverOf(NewAimlapiModel),
	"cometapi":          driverOf(NewCometAPIModel),
	"daoxe":             driverOf(NewDaoxeModel),
	"fish audio":        driverOf(NewFishAudioModel),
	"mistral":           driverOf(NewMistralModel),
	"upstage":           driverOf(NewUpstageModel),
	"stepfun":           driverOf(NewStepFunModel),
	"baichuan":          driverOf(NewBaichuanModel),
	"jina":              driverOf(NewJinaModel),
	"localai":           driverOf(NewLocalAIModel),
	"xinference":        driverOf(NewXinferenceModel),
	"astraflow":         driverOf(NewAstraflowModel),
	"modelscope":        driverOf(NewModelScopeModel),
	"longcat":           driverOf(NewLongCatModel),
	"tencent hunyuan":   driverOf(NewHunyuanModel),
	"tokenpony":         driverOf(NewTokenPonyModel),
	"tokenhub":          driverOf(NewTokenHubModel),
	"demon route":       driverOf(NewDemonRouteModel),
	"trustedrouter":     driverOf(NewTrustedRouterModel),
	"ai stupid level":   driverOf(NewAIStupidLevelModel),
	"novitaai":          driverOf(NewNovitaModel),
	"avian":             driverOf(NewAvianModel),
	"ragcon":            driverOf(NewRAGconModel),
	"replicate":         driverOf(NewReplicateModel),
	"togetherai":        driverOf(NewTogetherAIModel),
	"ppio":              driverOf(NewPPIOModel),
	"voyage ai":         driverOf(NewVoyageModel),
	"paddleocr":         driverOf(NewPaddleOCRModel),
	"somark":            driverOf(NewSoMarkModel),
	"xunfei spark":      driverOf(NewXunFeiModel),
	"deepinfra":         driverOf(NewDeepInfraModel),
	"mineru.net":        driverOf(NewMinerUModel),
	"jiekou.ai":         driverOf(NewJieKouAIModel),
	"302.ai":            driverOf(NewAI302Model),
	"mineru":            driverOf(NewMinerLocalUModel),
	"monkeyocrv2":       driverOf(NewMonkeyOCRv2Model),
	// MonkeyOCR's RAGFlow adapter uses the same /file_parse ZIP protocol as MinerU.
	"monkeyocr":       driverOf(NewMonkeyOCRModel),
	"unlimited_ocr":   driverOf(NewUnlimitedOCRModel),
	"unlimited-ocr-2": driverOf(NewUnlimitedOCRModel),
	"futurmix":        driverOf(NewFuturMixModel),
	"perplexity":      driverOf(NewPerplexityModel),
	"gpustack":        driverOf(NewGPUStackModel),
	"n1n":             driverOf(NewN1NModel),
	"bedrock":         driverOf(NewBedrockModel),
	"paddleocr.local": driverOf(NewPaddleOCRLocalModel),
	"minicpm-ocr":     driverOf(NewMiniCPMOCRModel),
	"orcarouter":      driverOf(NewOrcaRouterModel),
	"huaweicloud":     driverOf(NewHuaweiCloudModel),
	"qiniu":           driverOf(NewQiniuModel),
	"xiaomi":          driverOf(NewXiaomiModel),
	"funasr":          driverOf(NewFunASRModel),
	"greenpt":         driverOf(NewGreenPTModel),
	"synthorai":       driverOf(NewSynthoraiModel),
	"radeon cloud":    driverOf(NewRadeonCloudModel),
	"anonrouter":      driverOf(NewAnonRouterModel),
	"api-route":       driverOf(NewApiRouteModel),
	"shengsuanyun":    driverOf(NewShengsuanyunModel),
	"opper":           driverOf(NewOpperModel),
	"empiriolabs ai":  driverOf(NewEmpirioLabsModel),
	"runcrate":        driverOf(NewRuncrateModel),
	// System One protocol, like "systemone", with Nace's own model catalog.
	"nace":             driverOf(NewNaceModel),
	"worldrouter":      driverOf(NewWorldRouterModel),
	"cloudgpu":         driverOf(NewCloudGPUModel),
	"obscurify.ai":     driverOf(NewObscurifyModel),
	"cheapaimodel":     driverOf(NewCheapaimodelModel),
	"new api":          driverOf(NewNewAPIModel),
	"hostinger router": driverOf(NewHostingerRouterModel),
	"wally":            driverOf(NewWallyModel),
	"onomeo":           driverOf(NewOnomeoModel),
	"synap":            driverOf(NewSynapModel),
	"wiro ai":          driverOf(NewWiroModel),
	"crusoe":           driverOf(NewCrusoeModel),
	"martllm":          driverOf(NewMartLLMModel),
	"hopbase":          driverOf(NewHopBaseModel),
	"greennode":        driverOf(NewGreenNodeModel),
	"morse":            driverOf(NewMorseModel),
	"scaleway":         driverOf(NewScalewayModel),
	"teamorouter":      driverOf(NewTeamoRouterModel),
	"straitly":         driverOf(NewStraitlyModel),
	"sarvam":           driverOf(NewSarvamModel),
	"uncensoredlabs":   driverOf(NewUncensoredLabsModel),
	"lunomi":           driverOf(NewLunomiModel),
	"ruapi":            driverOf(NewRuAPIModel),
	"vuto":             driverOf(NewVutoModel),
	"infer":            driverOf(NewInferModel),
	"atmorouter":       driverOf(NewAtmoRouterModel),
	"amd token lab":    driverOf(NewAMDTokenLabModel),
	"bf16":             driverOf(NewBF16Model),
	"airub":            driverOf(NewAirubModel),
	"wafer":            driverOf(NewWaferModel),
}

// CreateModelDriver creates a ModelDriver for the given provider and model.
// The provider name is matched in lower case; a provider no driver is
// registered for gets the dummy driver.
func (f *ModelFactory) CreateModelDriver(providerName string, baseURL map[string]string, urlSuffix URLSuffix) (ModelDriver, error) {
	providerLower := strings.ToLower(providerName)
	if driver := newLocalOCRDriver(providerLower, baseURL, urlSuffix); driver != nil {
		return driver, nil
	}
	if newDriver, ok := modelDriverConstructors[providerLower]; ok {
		return newDriver(baseURL, urlSuffix), nil
	}
	return NewDummyModel(baseURL, urlSuffix), nil
}
