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

var modelDriverConstructors = map[string]modelDriverConstructor{
	"deepdoc":               func(u map[string]string, s URLSuffix) ModelDriver { return NewDeepDocModel(u, s) },
	"anthropic":             func(u map[string]string, s URLSuffix) ModelDriver { return NewAnthropicModel(u, s) },
	"zhipu-ai":              func(u map[string]string, s URLSuffix) ModelDriver { return NewZhipuAIModel(u, s) },
	"deepseek":              func(u map[string]string, s URLSuffix) ModelDriver { return NewDeepSeekModel(u, s) },
	"moonshot":              func(u map[string]string, s URLSuffix) ModelDriver { return NewMoonshotModel(u, s) },
	"minimax":               func(u map[string]string, s URLSuffix) ModelDriver { return NewMinimaxModel(u, s) },
	"giteeai":               func(u map[string]string, s URLSuffix) ModelDriver { return NewGiteeModel(u, s) },
	"siliconflow":           func(u map[string]string, s URLSuffix) ModelDriver { return NewSiliconflowModel(u, s) },
	"gemini":                func(u map[string]string, s URLSuffix) ModelDriver { return NewGoogleModel(u, s) },
	"tongyi-qianwen":        func(u map[string]string, s URLSuffix) ModelDriver { return NewAliyunModel(u, s) },
	"volcengine":            func(u map[string]string, s URLSuffix) ModelDriver { return NewVolcEngine(u, s) },
	"vllm":                  func(u map[string]string, s URLSuffix) ModelDriver { return NewVllmModel(u, s) },
	"openai-api-compatible": func(u map[string]string, s URLSuffix) ModelDriver { return NewOpenAIAPICompatibleModel(u, s) },
	// Not chat-completions-shaped: this provider speaks TypeSafe System One,
	// where one request carries many questions and the answer is a labelled
	// verdict per question rather than a message.
	"systemone":         func(u map[string]string, s URLSuffix) ModelDriver { return NewSystemOneModel(u, s) },
	"mws":               func(u map[string]string, s URLSuffix) ModelDriver { return NewMWSModel(u, s) },
	"xai":               func(u map[string]string, s URLSuffix) ModelDriver { return NewXAIModel(u, s) },
	"hubris":            func(u map[string]string, s URLSuffix) ModelDriver { return NewHubrisModel(u, s) },
	"lm-studio":         func(u map[string]string, s URLSuffix) ModelDriver { return NewLmStudioModel(u, s) },
	"llmman":            func(u map[string]string, s URLSuffix) ModelDriver { return NewLlmmanModel(u, s) },
	"ollama":            func(u map[string]string, s URLSuffix) ModelDriver { return NewOllamaModel(u, s) },
	"openai":            func(u map[string]string, s URLSuffix) ModelDriver { return NewOpenAIModel(u, s) },
	"groq":              func(u map[string]string, s URLSuffix) ModelDriver { return NewGroqModel(u, s) },
	"azure-openai":      func(u map[string]string, s URLSuffix) ModelDriver { return NewAzureOpenAIModel(u, s) },
	"nvidia":            func(u map[string]string, s URLSuffix) ModelDriver { return NewNvidiaModel(u, s) },
	"openrouter":        func(u map[string]string, s URLSuffix) ModelDriver { return NewOpenRouterModel(u, s) },
	"huggingface":       func(u map[string]string, s URLSuffix) ModelDriver { return NewHuggingFaceModel(u, s) },
	"baiduyiyan":        func(u map[string]string, s URLSuffix) ModelDriver { return NewBaiduModel(u, s) },
	"cheaper inference": func(u map[string]string, s URLSuffix) ModelDriver { return NewCheaperInferenceModel(u, s) },
	"cohere":            func(u map[string]string, s URLSuffix) ModelDriver { return NewCoHereModel(u, s) },
	"aimlapi.com":       func(u map[string]string, s URLSuffix) ModelDriver { return NewAimlapiModel(u, s) },
	"cometapi":          func(u map[string]string, s URLSuffix) ModelDriver { return NewCometAPIModel(u, s) },
	"daoxe":             func(u map[string]string, s URLSuffix) ModelDriver { return NewDaoxeModel(u, s) },
	"fish audio":        func(u map[string]string, s URLSuffix) ModelDriver { return NewFishAudioModel(u, s) },
	"mistral":           func(u map[string]string, s URLSuffix) ModelDriver { return NewMistralModel(u, s) },
	"upstage":           func(u map[string]string, s URLSuffix) ModelDriver { return NewUpstageModel(u, s) },
	"stepfun":           func(u map[string]string, s URLSuffix) ModelDriver { return NewStepFunModel(u, s) },
	"baichuan":          func(u map[string]string, s URLSuffix) ModelDriver { return NewBaichuanModel(u, s) },
	"jina":              func(u map[string]string, s URLSuffix) ModelDriver { return NewJinaModel(u, s) },
	"localai":           func(u map[string]string, s URLSuffix) ModelDriver { return NewLocalAIModel(u, s) },
	"xinference":        func(u map[string]string, s URLSuffix) ModelDriver { return NewXinferenceModel(u, s) },
	"astraflow":         func(u map[string]string, s URLSuffix) ModelDriver { return NewAstraflowModel(u, s) },
	"modelscope":        func(u map[string]string, s URLSuffix) ModelDriver { return NewModelScopeModel(u, s) },
	"longcat":           func(u map[string]string, s URLSuffix) ModelDriver { return NewLongCatModel(u, s) },
	"tencent hunyuan":   func(u map[string]string, s URLSuffix) ModelDriver { return NewHunyuanModel(u, s) },
	"tokenpony":         func(u map[string]string, s URLSuffix) ModelDriver { return NewTokenPonyModel(u, s) },
	"tokenhub":          func(u map[string]string, s URLSuffix) ModelDriver { return NewTokenHubModel(u, s) },
	"demon route":       func(u map[string]string, s URLSuffix) ModelDriver { return NewDemonRouteModel(u, s) },
	"trustedrouter":     func(u map[string]string, s URLSuffix) ModelDriver { return NewTrustedRouterModel(u, s) },
	"ai stupid level":   func(u map[string]string, s URLSuffix) ModelDriver { return NewAIStupidLevelModel(u, s) },
	"novitaai":          func(u map[string]string, s URLSuffix) ModelDriver { return NewNovitaModel(u, s) },
	"avian":             func(u map[string]string, s URLSuffix) ModelDriver { return NewAvianModel(u, s) },
	"ragcon":            func(u map[string]string, s URLSuffix) ModelDriver { return NewRAGconModel(u, s) },
	"replicate":         func(u map[string]string, s URLSuffix) ModelDriver { return NewReplicateModel(u, s) },
	"togetherai":        func(u map[string]string, s URLSuffix) ModelDriver { return NewTogetherAIModel(u, s) },
	"ppio":              func(u map[string]string, s URLSuffix) ModelDriver { return NewPPIOModel(u, s) },
	"voyage ai":         func(u map[string]string, s URLSuffix) ModelDriver { return NewVoyageModel(u, s) },
	"paddleocr":         func(u map[string]string, s URLSuffix) ModelDriver { return NewPaddleOCRModel(u, s) },
	"somark":            func(u map[string]string, s URLSuffix) ModelDriver { return NewSoMarkModel(u, s) },
	"xunfei spark":      func(u map[string]string, s URLSuffix) ModelDriver { return NewXunFeiModel(u, s) },
	"deepinfra":         func(u map[string]string, s URLSuffix) ModelDriver { return NewDeepInfraModel(u, s) },
	"mineru.net":        func(u map[string]string, s URLSuffix) ModelDriver { return NewMinerUModel(u, s) },
	"jiekou.ai":         func(u map[string]string, s URLSuffix) ModelDriver { return NewJieKouAIModel(u, s) },
	"302.ai":            func(u map[string]string, s URLSuffix) ModelDriver { return NewAI302Model(u, s) },
	"mineru":            func(u map[string]string, s URLSuffix) ModelDriver { return NewMinerLocalUModel(u, s) },
	"xiaomiocr":         func(u map[string]string, s URLSuffix) ModelDriver { return newXiaomiOCRModel(u, s) },
	"ovisocr2":          func(u map[string]string, s URLSuffix) ModelDriver { return newOvisOCR2Model(u, s) },
	"monkeyocrv2":       func(u map[string]string, s URLSuffix) ModelDriver { return NewMonkeyOCRv2Model(u, s) },
	// MonkeyOCR's RAGFlow adapter uses the same /file_parse ZIP protocol as MinerU.
	"monkeyocr":       func(u map[string]string, s URLSuffix) ModelDriver { return NewMonkeyOCRModel(u, s) },
	"unlimited_ocr":   func(u map[string]string, s URLSuffix) ModelDriver { return NewUnlimitedOCRModel(u, s) },
	"unlimited-ocr-2": func(u map[string]string, s URLSuffix) ModelDriver { return NewUnlimitedOCRModel(u, s) },
	"futurmix":        func(u map[string]string, s URLSuffix) ModelDriver { return NewFuturMixModel(u, s) },
	"perplexity":      func(u map[string]string, s URLSuffix) ModelDriver { return NewPerplexityModel(u, s) },
	"gpustack":        func(u map[string]string, s URLSuffix) ModelDriver { return NewGPUStackModel(u, s) },
	"n1n":             func(u map[string]string, s URLSuffix) ModelDriver { return NewN1NModel(u, s) },
	"bedrock":         func(u map[string]string, s URLSuffix) ModelDriver { return NewBedrockModel(u, s) },
	"paddleocr.local": func(u map[string]string, s URLSuffix) ModelDriver { return NewPaddleOCRLocalModel(u, s) },
	"minicpm-ocr":     func(u map[string]string, s URLSuffix) ModelDriver { return NewMiniCPMOCRModel(u, s) },
	"orcarouter":      func(u map[string]string, s URLSuffix) ModelDriver { return NewOrcaRouterModel(u, s) },
	"huaweicloud":     func(u map[string]string, s URLSuffix) ModelDriver { return NewHuaweiCloudModel(u, s) },
	"qiniu":           func(u map[string]string, s URLSuffix) ModelDriver { return NewQiniuModel(u, s) },
	"xiaomi":          func(u map[string]string, s URLSuffix) ModelDriver { return NewXiaomiModel(u, s) },
	"funasr":          func(u map[string]string, s URLSuffix) ModelDriver { return NewFunASRModel(u, s) },
	"greenpt":         func(u map[string]string, s URLSuffix) ModelDriver { return NewGreenPTModel(u, s) },
	"synthorai":       func(u map[string]string, s URLSuffix) ModelDriver { return NewSynthoraiModel(u, s) },
	"radeon cloud":    func(u map[string]string, s URLSuffix) ModelDriver { return NewRadeonCloudModel(u, s) },
	"anonrouter":      func(u map[string]string, s URLSuffix) ModelDriver { return NewAnonRouterModel(u, s) },
	"api-route":       func(u map[string]string, s URLSuffix) ModelDriver { return NewApiRouteModel(u, s) },
	"shengsuanyun":    func(u map[string]string, s URLSuffix) ModelDriver { return NewShengsuanyunModel(u, s) },
	"opper":           func(u map[string]string, s URLSuffix) ModelDriver { return NewOpperModel(u, s) },
	"empiriolabs ai":  func(u map[string]string, s URLSuffix) ModelDriver { return NewEmpirioLabsModel(u, s) },
	"runcrate":        func(u map[string]string, s URLSuffix) ModelDriver { return NewRuncrateModel(u, s) },
	// System One protocol, like "systemone", with Nace's own model catalog.
	"nace":             func(u map[string]string, s URLSuffix) ModelDriver { return NewNaceModel(u, s) },
	"worldrouter":      func(u map[string]string, s URLSuffix) ModelDriver { return NewWorldRouterModel(u, s) },
	"cloudgpu":         func(u map[string]string, s URLSuffix) ModelDriver { return NewCloudGPUModel(u, s) },
	"obscurify.ai":     func(u map[string]string, s URLSuffix) ModelDriver { return NewObscurifyModel(u, s) },
	"cheapaimodel":     func(u map[string]string, s URLSuffix) ModelDriver { return NewCheapaimodelModel(u, s) },
	"new api":          func(u map[string]string, s URLSuffix) ModelDriver { return NewNewAPIModel(u, s) },
	"hostinger router": func(u map[string]string, s URLSuffix) ModelDriver { return NewHostingerRouterModel(u, s) },
	"wally":            func(u map[string]string, s URLSuffix) ModelDriver { return NewWallyModel(u, s) },
	"onomeo":           func(u map[string]string, s URLSuffix) ModelDriver { return NewOnomeoModel(u, s) },
	"synap":            func(u map[string]string, s URLSuffix) ModelDriver { return NewSynapModel(u, s) },
	"wiro ai":          func(u map[string]string, s URLSuffix) ModelDriver { return NewWiroModel(u, s) },
	"crusoe":           func(u map[string]string, s URLSuffix) ModelDriver { return NewCrusoeModel(u, s) },
	"martllm":          func(u map[string]string, s URLSuffix) ModelDriver { return NewMartLLMModel(u, s) },
	"hopbase":          func(u map[string]string, s URLSuffix) ModelDriver { return NewHopBaseModel(u, s) },
	"greennode":        func(u map[string]string, s URLSuffix) ModelDriver { return NewGreenNodeModel(u, s) },
	"morse":            func(u map[string]string, s URLSuffix) ModelDriver { return NewMorseModel(u, s) },
	"scaleway":         func(u map[string]string, s URLSuffix) ModelDriver { return NewScalewayModel(u, s) },
	"teamorouter":      func(u map[string]string, s URLSuffix) ModelDriver { return NewTeamoRouterModel(u, s) },
	"straitly":         func(u map[string]string, s URLSuffix) ModelDriver { return NewStraitlyModel(u, s) },
	"sarvam":           func(u map[string]string, s URLSuffix) ModelDriver { return NewSarvamModel(u, s) },
	"uncensoredlabs":   func(u map[string]string, s URLSuffix) ModelDriver { return NewUncensoredLabsModel(u, s) },
	"lunomi":           func(u map[string]string, s URLSuffix) ModelDriver { return NewLunomiModel(u, s) },
	"ruapi":            func(u map[string]string, s URLSuffix) ModelDriver { return NewRuAPIModel(u, s) },
	"vuto":             func(u map[string]string, s URLSuffix) ModelDriver { return NewVutoModel(u, s) },
	"infer":            func(u map[string]string, s URLSuffix) ModelDriver { return NewInferModel(u, s) },
	"atmorouter":       func(u map[string]string, s URLSuffix) ModelDriver { return NewAtmoRouterModel(u, s) },
	"amd token lab":    func(u map[string]string, s URLSuffix) ModelDriver { return NewAMDTokenLabModel(u, s) },
	"bf16":             func(u map[string]string, s URLSuffix) ModelDriver { return NewBF16Model(u, s) },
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
	if ctor, ok := modelDriverConstructors[strings.ToLower(providerName)]; ok {
		return ctor(baseURL, urlSuffix), nil
	}
	return NewDummyModel(baseURL, urlSuffix), nil
}
