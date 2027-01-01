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

import "strings"

// ModelFactory creates ModelDriver instances based on provider name
type ModelFactory struct {
}

// NewModelFactory creates a new ModelFactory
func NewModelFactory() *ModelFactory {
	return &ModelFactory{}
}

type driverConstructor func(map[string]string, URLSuffix) ModelDriver

// Adapt constructors returning concrete driver types to the registry signature.
func registerDriver[T ModelDriver](newDriver func(map[string]string, URLSuffix) T) driverConstructor {
	return func(urls map[string]string, suffix URLSuffix) ModelDriver { return newDriver(urls, suffix) }
}

var modelDrivers = map[string]driverConstructor{
	"deepdoc":               registerDriver(NewDeepDocModel),
	"xiaomiocr":             registerDriver(newXiaomiOCRModel),
	"ovisocr3":              registerDriver(newOvisOCR3Model),
	"anthropic":             registerDriver(NewAnthropicModel),
	"zhipu-ai":              registerDriver(NewZhipuAIModel),
	"deepseek":              registerDriver(NewDeepSeekModel),
	"moonshot":              registerDriver(NewMoonshotModel),
	"minimax":               registerDriver(NewMinimaxModel),
	"giteeai":               registerDriver(NewGiteeModel),
	"siliconflow":           registerDriver(NewSiliconflowModel),
	"gemini":                registerDriver(NewGoogleModel),
	"tongyi-qianwen":        registerDriver(NewAliyunModel),
	"volcengine":            registerDriver(NewVolcEngine),
	"vllm":                  registerDriver(NewVllmModel),
	"openai-api-compatible": registerDriver(NewOpenAIAPICompatibleModel),
	// Not chat-completions-shaped: this provider speaks TypeSafe System One,
	// where one request carries many questions and the answer is a labelled
	// verdict per question rather than a message.
	"systemone":         registerDriver(NewSystemOneModel),
	"mws":               registerDriver(NewMWSModel),
	"xai":               registerDriver(NewXAIModel),
	"hubris":            registerDriver(NewHubrisModel),
	"lm-studio":         registerDriver(NewLmStudioModel),
	"llmman":            registerDriver(NewLlmmanModel),
	"ollama":            registerDriver(NewOllamaModel),
	"openai":            registerDriver(NewOpenAIModel),
	"groq":              registerDriver(NewGroqModel),
	"azure-openai":      registerDriver(NewAzureOpenAIModel),
	"nvidia":            registerDriver(NewNvidiaModel),
	"openrouter":        registerDriver(NewOpenRouterModel),
	"huggingface":       registerDriver(NewHuggingFaceModel),
	"baiduyiyan":        registerDriver(NewBaiduModel),
	"cheaper inference": registerDriver(NewCheaperInferenceModel),
	"cohere":            registerDriver(NewCoHereModel),
	"aimlapi.com":       registerDriver(NewAimlapiModel),
	"cometapi":          registerDriver(NewCometAPIModel),
	"daoxe":             registerDriver(NewDaoxeModel),
	"fish audio":        registerDriver(NewFishAudioModel),
	"mistral":           registerDriver(NewMistralModel),
	"upstage":           registerDriver(NewUpstageModel),
	"stepfun":           registerDriver(NewStepFunModel),
	"baichuan":          registerDriver(NewBaichuanModel),
	"jina":              registerDriver(NewJinaModel),
	"localai":           registerDriver(NewLocalAIModel),
	"xinference":        registerDriver(NewXinferenceModel),
	"astraflow":         registerDriver(NewAstraflowModel),
	"modelscope":        registerDriver(NewModelScopeModel),
	"longcat":           registerDriver(NewLongCatModel),
	"tencent hunyuan":   registerDriver(NewHunyuanModel),
	"tokenpony":         registerDriver(NewTokenPonyModel),
	"tokenhub":          registerDriver(NewTokenHubModel),
	"demon route":       registerDriver(NewDemonRouteModel),
	"trustedrouter":     registerDriver(NewTrustedRouterModel),
	"ai stupid level":   registerDriver(NewAIStupidLevelModel),
	"novitaai":          registerDriver(NewNovitaModel),
	"avian":             registerDriver(NewAvianModel),
	"ragcon":            registerDriver(NewRAGconModel),
	"replicate":         registerDriver(NewReplicateModel),
	"togetherai":        registerDriver(NewTogetherAIModel),
	"ppio":              registerDriver(NewPPIOModel),
	"voyage ai":         registerDriver(NewVoyageModel),
	"paddleocr":         registerDriver(NewPaddleOCRModel),
	"somark":            registerDriver(NewSoMarkModel),
	"xunfei spark":      registerDriver(NewXunFeiModel),
	"deepinfra":         registerDriver(NewDeepInfraModel),
	"mineru.net":        registerDriver(NewMinerUModel),
	"jiekou.ai":         registerDriver(NewJieKouAIModel),
	"302.ai":            registerDriver(NewAI302Model),
	"mineru":            registerDriver(NewMinerLocalUModel),
	"monkeyocrv2":       registerDriver(NewMonkeyOCRv2Model),
	// MonkeyOCR's RAGFlow adapter uses the same /file_parse ZIP protocol as MinerU.
	"monkeyocr":       registerDriver(NewMonkeyOCRModel),
	"unlimited_ocr":   registerDriver(NewUnlimitedOCRModel),
	"unlimited-ocr-2": registerDriver(NewUnlimitedOCRModel),
	"futurmix":        registerDriver(NewFuturMixModel),
	"perplexity":      registerDriver(NewPerplexityModel),
	"gpustack":        registerDriver(NewGPUStackModel),
	"n1n":             registerDriver(NewN1NModel),
	"bedrock":         registerDriver(NewBedrockModel),
	"paddleocr.local": registerDriver(NewPaddleOCRLocalModel),
	"minicpm-ocr":     registerDriver(NewMiniCPMOCRModel),
	"orcarouter":      registerDriver(NewOrcaRouterModel),
	"huaweicloud":     registerDriver(NewHuaweiCloudModel),
	"qiniu":           registerDriver(NewQiniuModel),
	"xiaomi":          registerDriver(NewXiaomiModel),
	"funasr":          registerDriver(NewFunASRModel),
	"greenpt":         registerDriver(NewGreenPTModel),
	"synthorai":       registerDriver(NewSynthoraiModel),
	"radeon cloud":    registerDriver(NewRadeonCloudModel),
	"anonrouter":      registerDriver(NewAnonRouterModel),
	"api-route":       registerDriver(NewApiRouteModel),
	"shengsuanyun":    registerDriver(NewShengsuanyunModel),
	"opper":           registerDriver(NewOpperModel),
	"empiriolabs ai":  registerDriver(NewEmpirioLabsModel),
	"runcrate":        registerDriver(NewRuncrateModel),
	// System One protocol, like "systemone", with Nace's own model catalog.
	"nace":             registerDriver(NewNaceModel),
	"worldrouter":      registerDriver(NewWorldRouterModel),
	"cloudgpu":         registerDriver(NewCloudGPUModel),
	"obscurify.ai":     registerDriver(NewObscurifyModel),
	"cheapaimodel":     registerDriver(NewCheapaimodelModel),
	"new api":          registerDriver(NewNewAPIModel),
	"hostinger router": registerDriver(NewHostingerRouterModel),
	"lebrel":           registerDriver(NewLebrelModel),
	"wally":            registerDriver(NewWallyModel),
	"onomeo":           registerDriver(NewOnomeoModel),
	"synap":            registerDriver(NewSynapModel),
	"wiro ai":          registerDriver(NewWiroModel),
	"crusoe":           registerDriver(NewCrusoeModel),
	"martllm":          registerDriver(NewMartLLMModel),
	"hopbase":          registerDriver(NewHopBaseModel),
	"greennode":        registerDriver(NewGreenNodeModel),
	"morse":            registerDriver(NewMorseModel),
	"scaleway":         registerDriver(NewScalewayModel),
	"teamorouter":      registerDriver(NewTeamoRouterModel),
	"straitly":         registerDriver(NewStraitlyModel),
	"sarvam":           registerDriver(NewSarvamModel),
	"uncensoredlabs":   registerDriver(NewUncensoredLabsModel),
	"lunomi":           registerDriver(NewLunomiModel),
	"ruapi":            registerDriver(NewRuAPIModel),
	"vuto":             registerDriver(NewVutoModel),
	"infer":            registerDriver(NewInferModel),
	"atmorouter":       registerDriver(NewAtmoRouterModel),
	"amd token lab":    registerDriver(NewAMDTokenLabModel),
	"bf16":             registerDriver(NewBF16Model),
	"airub":            registerDriver(NewAirubModel),
	"flatkey":          registerDriver(NewFlatkeyModel),
	"beatapi":          registerDriver(NewBeatAPIModel),
	"guts verse":       registerDriver(NewGutsVerseModel),
	"ainestra cloud":   registerDriver(NewAinestraModel),
	"ainestra":         registerDriver(NewAinestraModel),
}

// CreateModelDriver creates a driver for a registered provider.
func (f *ModelFactory) CreateModelDriver(providerName string, baseURL map[string]string, urlSuffix URLSuffix) (ModelDriver, error) {
	if create := modelDrivers[strings.ToLower(providerName)]; create != nil {
		return create(baseURL, urlSuffix), nil
	}
	return NewDummyModel(baseURL, urlSuffix), nil
}
