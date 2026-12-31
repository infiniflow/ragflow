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

type modelDriverConstructor func(baseURL map[string]string, urlSuffix URLSuffix) ModelDriver

func driverCtor[T ModelDriver](fn func(map[string]string, URLSuffix) T) modelDriverConstructor {
	return func(baseURL map[string]string, urlSuffix URLSuffix) ModelDriver {
		return fn(baseURL, urlSuffix)
	}
}

var modelDriverRegistry = map[string]modelDriverConstructor{
	"deepdoc":               driverCtor(NewDeepDocModel),
	"xiaomiocr":             driverCtor(newXiaomiOCRModel),
	"ovisocr3":              driverCtor(newOvisOCR3Model),
	"anthropic":             driverCtor(NewAnthropicModel),
	"zhipu-ai":              driverCtor(NewZhipuAIModel),
	"deepseek":              driverCtor(NewDeepSeekModel),
	"moonshot":              driverCtor(NewMoonshotModel),
	"minimax":               driverCtor(NewMinimaxModel),
	"giteeai":               driverCtor(NewGiteeModel),
	"siliconflow":           driverCtor(NewSiliconflowModel),
	"gemini":                driverCtor(NewGoogleModel),
	"tongyi-qianwen":        driverCtor(NewAliyunModel),
	"volcengine":            driverCtor(NewVolcEngine),
	"vllm":                  driverCtor(NewVllmModel),
	"openai-api-compatible": driverCtor(NewOpenAIAPICompatibleModel),
	// Not chat-completions-shaped: this provider speaks TypeSafe System One,
	// where one request carries many questions and the answer is a labelled
	// verdict per question rather than a message.
	"systemone":         driverCtor(NewSystemOneModel),
	"mws":               driverCtor(NewMWSModel),
	"xai":               driverCtor(NewXAIModel),
	"hubris":            driverCtor(NewHubrisModel),
	"lm-studio":         driverCtor(NewLmStudioModel),
	"llmman":            driverCtor(NewLlmmanModel),
	"ollama":            driverCtor(NewOllamaModel),
	"openai":            driverCtor(NewOpenAIModel),
	"groq":              driverCtor(NewGroqModel),
	"azure-openai":      driverCtor(NewAzureOpenAIModel),
	"nvidia":            driverCtor(NewNvidiaModel),
	"openrouter":        driverCtor(NewOpenRouterModel),
	"huggingface":       driverCtor(NewHuggingFaceModel),
	"baiduyiyan":        driverCtor(NewBaiduModel),
	"cheaper inference": driverCtor(NewCheaperInferenceModel),
	"cohere":            driverCtor(NewCoHereModel),
	"aimlapi.com":       driverCtor(NewAimlapiModel),
	"cometapi":          driverCtor(NewCometAPIModel),
	"daoxe":             driverCtor(NewDaoxeModel),
	"fish audio":        driverCtor(NewFishAudioModel),
	"mistral":           driverCtor(NewMistralModel),
	"upstage":           driverCtor(NewUpstageModel),
	"stepfun":           driverCtor(NewStepFunModel),
	"baichuan":          driverCtor(NewBaichuanModel),
	"jina":              driverCtor(NewJinaModel),
	"localai":           driverCtor(NewLocalAIModel),
	"xinference":        driverCtor(NewXinferenceModel),
	"astraflow":         driverCtor(NewAstraflowModel),
	"modelscope":        driverCtor(NewModelScopeModel),
	"longcat":           driverCtor(NewLongCatModel),
	"tencent hunyuan":   driverCtor(NewHunyuanModel),
	"tokenpony":         driverCtor(NewTokenPonyModel),
	"tokenhub":          driverCtor(NewTokenHubModel),
	"demon route":       driverCtor(NewDemonRouteModel),
	"trustedrouter":     driverCtor(NewTrustedRouterModel),
	"ai stupid level":   driverCtor(NewAIStupidLevelModel),
	"novitaai":          driverCtor(NewNovitaModel),
	"avian":             driverCtor(NewAvianModel),
	"ragcon":            driverCtor(NewRAGconModel),
	"replicate":         driverCtor(NewReplicateModel),
	"togetherai":        driverCtor(NewTogetherAIModel),
	"ppio":              driverCtor(NewPPIOModel),
	"voyage ai":         driverCtor(NewVoyageModel),
	"paddleocr":         driverCtor(NewPaddleOCRModel),
	"somark":            driverCtor(NewSoMarkModel),
	"xunfei spark":      driverCtor(NewXunFeiModel),
	"deepinfra":         driverCtor(NewDeepInfraModel),
	"mineru.net":        driverCtor(NewMinerUModel),
	"jiekou.ai":         driverCtor(NewJieKouAIModel),
	"302.ai":            driverCtor(NewAI302Model),
	"mineru":            driverCtor(NewMinerLocalUModel),
	"monkeyocrv2":       driverCtor(NewMonkeyOCRv2Model),
	// MonkeyOCR's RAGFlow adapter uses the same /file_parse ZIP protocol as MinerU.
	"monkeyocr":       driverCtor(NewMonkeyOCRModel),
	"unlimited_ocr":   driverCtor(NewUnlimitedOCRModel),
	"unlimited-ocr-2": driverCtor(NewUnlimitedOCRModel),
	"futurmix":        driverCtor(NewFuturMixModel),
	"perplexity":      driverCtor(NewPerplexityModel),
	"gpustack":        driverCtor(NewGPUStackModel),
	"n1n":             driverCtor(NewN1NModel),
	"bedrock":         driverCtor(NewBedrockModel),
	"paddleocr.local": driverCtor(NewPaddleOCRLocalModel),
	"minicpm-ocr":     driverCtor(NewMiniCPMOCRModel),
	"orcarouter":      driverCtor(NewOrcaRouterModel),
	"huaweicloud":     driverCtor(NewHuaweiCloudModel),
	"qiniu":           driverCtor(NewQiniuModel),
	"xiaomi":          driverCtor(NewXiaomiModel),
	"funasr":          driverCtor(NewFunASRModel),
	"greenpt":         driverCtor(NewGreenPTModel),
	"synthorai":       driverCtor(NewSynthoraiModel),
	"radeon cloud":    driverCtor(NewRadeonCloudModel),
	"anonrouter":      driverCtor(NewAnonRouterModel),
	"api-route":       driverCtor(NewApiRouteModel),
	"shengsuanyun":    driverCtor(NewShengsuanyunModel),
	"opper":           driverCtor(NewOpperModel),
	"empiriolabs ai":  driverCtor(NewEmpirioLabsModel),
	"runcrate":        driverCtor(NewRuncrateModel),
	// System One protocol, like "systemone", with Nace's own model catalog.
	"nace":             driverCtor(NewNaceModel),
	"worldrouter":      driverCtor(NewWorldRouterModel),
	"cloudgpu":         driverCtor(NewCloudGPUModel),
	"obscurify.ai":     driverCtor(NewObscurifyModel),
	"cheapaimodel":     driverCtor(NewCheapaimodelModel),
	"new api":          driverCtor(NewNewAPIModel),
	"hostinger router": driverCtor(NewHostingerRouterModel),
	"wally":            driverCtor(NewWallyModel),
	"onomeo":           driverCtor(NewOnomeoModel),
	"synap":            driverCtor(NewSynapModel),
	"wiro ai":          driverCtor(NewWiroModel),
	"crusoe":           driverCtor(NewCrusoeModel),
	"martllm":          driverCtor(NewMartLLMModel),
	"hopbase":          driverCtor(NewHopBaseModel),
	"greennode":        driverCtor(NewGreenNodeModel),
	"morse":            driverCtor(NewMorseModel),
	"scaleway":         driverCtor(NewScalewayModel),
	"teamorouter":      driverCtor(NewTeamoRouterModel),
	"straitly":         driverCtor(NewStraitlyModel),
	"sarvam":           driverCtor(NewSarvamModel),
	"uncensoredlabs":   driverCtor(NewUncensoredLabsModel),
	"lunomi":           driverCtor(NewLunomiModel),
	"ruapi":            driverCtor(NewRuAPIModel),
	"vuto":             driverCtor(NewVutoModel),
	"infer":            driverCtor(NewInferModel),
	"atmorouter":       driverCtor(NewAtmoRouterModel),
	"amd token lab":    driverCtor(NewAMDTokenLabModel),
	"bf16":             driverCtor(NewBF16Model),
	"airub":            driverCtor(NewAirubModel),
	"flatkey":          driverCtor(NewFlatkeyModel),
	"ainestra cloud":   driverCtor(NewAinestraModel),
	"ainestra":         driverCtor(NewAinestraModel),
}

// ModelFactory creates ModelDriver instances based on provider name
type ModelFactory struct {
}

// NewModelFactory creates a new ModelFactory
func NewModelFactory() *ModelFactory {
	return &ModelFactory{}
}

// CreateModelDriver creates a ModelDriver for the given provider and model
func (f *ModelFactory) CreateModelDriver(providerName string, baseURL map[string]string, urlSuffix URLSuffix) (ModelDriver, error) {
	if ctor, ok := modelDriverRegistry[strings.ToLower(providerName)]; ok {
		return ctor(baseURL, urlSuffix), nil
	}
	return NewDummyModel(baseURL, urlSuffix), nil
}
