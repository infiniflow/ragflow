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

// CreateModelDriver creates a ModelDriver for the given provider and model
func (f *ModelFactory) CreateModelDriver(providerName string, baseURL map[string]string, urlSuffix URLSuffix) (ModelDriver, error) {
	providerLower := strings.ToLower(providerName)
	if driver := newLocalOCRDriver(providerLower, baseURL, urlSuffix); driver != nil {
		return driver, nil
	}
	switch providerLower {
	case "anthropic":
		return NewAnthropicModel(baseURL, urlSuffix), nil
	case "zhipu-ai":
		return NewZhipuAIModel(baseURL, urlSuffix), nil
	case "deepseek":
		return NewDeepSeekModel(baseURL, urlSuffix), nil
	case "moonshot":
		return NewMoonshotModel(baseURL, urlSuffix), nil
	case "minimax":
		return NewMinimaxModel(baseURL, urlSuffix), nil
	case "giteeai":
		return NewGiteeModel(baseURL, urlSuffix), nil
	case "siliconflow":
		return NewSiliconflowModel(baseURL, urlSuffix), nil
	case "gemini":
		return NewGoogleModel(baseURL, urlSuffix), nil
	case "tongyi-qianwen":
		return NewAliyunModel(baseURL, urlSuffix), nil
	case "volcengine":
		return NewVolcEngine(baseURL, urlSuffix), nil
	case "vllm":
		return NewVllmModel(baseURL, urlSuffix), nil
	case "openai-api-compatible":
		return NewOpenAIAPICompatibleModel(baseURL, urlSuffix), nil
	case "systemone":
		// Not chat-completions-shaped: this provider speaks TypeSafe System One,
		// where one request carries many questions and the answer is a labelled
		// verdict per question rather than a message.
		return NewSystemOneModel(baseURL, urlSuffix), nil
	case "mws":
		return NewMWSModel(baseURL, urlSuffix), nil
	case "xai":
		return NewXAIModel(baseURL, urlSuffix), nil
	case "hubris":
		return NewHubrisModel(baseURL, urlSuffix), nil
	case "lm-studio":
		return NewLmStudioModel(baseURL, urlSuffix), nil
	case "llmman":
		return NewLlmmanModel(baseURL, urlSuffix), nil
	case "ollama":
		return NewOllamaModel(baseURL, urlSuffix), nil
	case "openai":
		return NewOpenAIModel(baseURL, urlSuffix), nil
	case "groq":
		return NewGroqModel(baseURL, urlSuffix), nil
	case "azure-openai":
		return NewAzureOpenAIModel(baseURL, urlSuffix), nil
	case "nvidia":
		return NewNvidiaModel(baseURL, urlSuffix), nil
	case "openrouter":
		return NewOpenRouterModel(baseURL, urlSuffix), nil
	case "huggingface":
		return NewHuggingFaceModel(baseURL, urlSuffix), nil
	case "baiduyiyan":
		return NewBaiduModel(baseURL, urlSuffix), nil
	case "cheaper inference":
		return NewCheaperInferenceModel(baseURL, urlSuffix), nil
	case "cohere":
		return NewCoHereModel(baseURL, urlSuffix), nil
	case "aimlapi.com":
		return NewAimlapiModel(baseURL, urlSuffix), nil
	case "cometapi":
		return NewCometAPIModel(baseURL, urlSuffix), nil
	case "daoxe":
		return NewDaoxeModel(baseURL, urlSuffix), nil
	case "fish audio":
		return NewFishAudioModel(baseURL, urlSuffix), nil
	case "mistral":
		return NewMistralModel(baseURL, urlSuffix), nil
	case "upstage":
		return NewUpstageModel(baseURL, urlSuffix), nil
	case "stepfun":
		return NewStepFunModel(baseURL, urlSuffix), nil
	case "baichuan":
		return NewBaichuanModel(baseURL, urlSuffix), nil
	case "jina":
		return NewJinaModel(baseURL, urlSuffix), nil
	case "localai":
		return NewLocalAIModel(baseURL, urlSuffix), nil
	case "xinference":
		return NewXinferenceModel(baseURL, urlSuffix), nil
	case "astraflow":
		return NewAstraflowModel(baseURL, urlSuffix), nil
	case "modelscope":
		return NewModelScopeModel(baseURL, urlSuffix), nil
	case "longcat":
		return NewLongCatModel(baseURL, urlSuffix), nil
	case "tencent hunyuan":
		return NewHunyuanModel(baseURL, urlSuffix), nil
	case "tokenpony":
		return NewTokenPonyModel(baseURL, urlSuffix), nil
	case "tokenhub":
		return NewTokenHubModel(baseURL, urlSuffix), nil
	case "demon route":
		return NewDemonRouteModel(baseURL, urlSuffix), nil
	case "trustedrouter":
		return NewTrustedRouterModel(baseURL, urlSuffix), nil
	case "ai stupid level":
		return NewAIStupidLevelModel(baseURL, urlSuffix), nil
	case "novitaai":
		return NewNovitaModel(baseURL, urlSuffix), nil
	case "avian":
		return NewAvianModel(baseURL, urlSuffix), nil
	case "ragcon":
		return NewRAGconModel(baseURL, urlSuffix), nil
	case "replicate":
		return NewReplicateModel(baseURL, urlSuffix), nil
	case "togetherai":
		return NewTogetherAIModel(baseURL, urlSuffix), nil
	case "ppio":
		return NewPPIOModel(baseURL, urlSuffix), nil
	case "voyage ai":
		return NewVoyageModel(baseURL, urlSuffix), nil
	case "paddleocr":
		return NewPaddleOCRModel(baseURL, urlSuffix), nil
	case "somark":
		return NewSoMarkModel(baseURL, urlSuffix), nil
	case "xunfei spark":
		return NewXunFeiModel(baseURL, urlSuffix), nil
	case "deepinfra":
		return NewDeepInfraModel(baseURL, urlSuffix), nil
	case "mineru.net":
		return NewMinerUModel(baseURL, urlSuffix), nil
	case "jiekou.ai":
		return NewJieKouAIModel(baseURL, urlSuffix), nil
	case "302.ai":
		return NewAI302Model(baseURL, urlSuffix), nil
	case "mineru":
		return NewMinerLocalUModel(baseURL, urlSuffix), nil
	case "monkeyocrv2":
		return NewMonkeyOCRv2Model(baseURL, urlSuffix), nil
	case "monkeyocr":
		// MonkeyOCR's RAGFlow adapter uses the same /file_parse ZIP protocol as MinerU.
		return NewMonkeyOCRModel(baseURL, urlSuffix), nil
	case "unlimited_ocr", "unlimited-ocr-2":
		return NewUnlimitedOCRModel(baseURL, urlSuffix), nil
	case "futurmix":
		return NewFuturMixModel(baseURL, urlSuffix), nil
	case "perplexity":
		return NewPerplexityModel(baseURL, urlSuffix), nil
	case "gpustack":
		return NewGPUStackModel(baseURL, urlSuffix), nil
	case "n1n":
		return NewN1NModel(baseURL, urlSuffix), nil
	case "bedrock":
		return NewBedrockModel(baseURL, urlSuffix), nil
	case "paddleocr.local":
		return NewPaddleOCRLocalModel(baseURL, urlSuffix), nil
	case "minicpm-ocr":
		return NewMiniCPMOCRModel(baseURL, urlSuffix), nil
	case "orcarouter":
		return NewOrcaRouterModel(baseURL, urlSuffix), nil
	case "huaweicloud":
		return NewHuaweiCloudModel(baseURL, urlSuffix), nil
	case "qiniu":
		return NewQiniuModel(baseURL, urlSuffix), nil
	case "xiaomi":
		return NewXiaomiModel(baseURL, urlSuffix), nil
	case "funasr":
		return NewFunASRModel(baseURL, urlSuffix), nil
	case "greenpt":
		return NewGreenPTModel(baseURL, urlSuffix), nil
	case "synthorai":
		return NewSynthoraiModel(baseURL, urlSuffix), nil
	case "radeon cloud":
		return NewRadeonCloudModel(baseURL, urlSuffix), nil
	case "anonrouter":
		return NewAnonRouterModel(baseURL, urlSuffix), nil
	case "api-route":
		return NewApiRouteModel(baseURL, urlSuffix), nil
	case "shengsuanyun":
		return NewShengsuanyunModel(baseURL, urlSuffix), nil
	case "opper":
		return NewOpperModel(baseURL, urlSuffix), nil
	case "empiriolabs ai":
		return NewEmpirioLabsModel(baseURL, urlSuffix), nil
	case "runcrate":
		return NewRuncrateModel(baseURL, urlSuffix), nil
	case "nace":
		// System One protocol, like "systemone", with Nace's own model catalog.
		return NewNaceModel(baseURL, urlSuffix), nil
	case "worldrouter":
		return NewWorldRouterModel(baseURL, urlSuffix), nil
	case "cloudgpu":
		return NewCloudGPUModel(baseURL, urlSuffix), nil
	case "obscurify.ai":
		return NewObscurifyModel(baseURL, urlSuffix), nil
	case "cheapaimodel":
		return NewCheapaimodelModel(baseURL, urlSuffix), nil
	case "new api":
		return NewNewAPIModel(baseURL, urlSuffix), nil
	case "hostinger router":
		return NewHostingerRouterModel(baseURL, urlSuffix), nil
	case "wally":
		return NewWallyModel(baseURL, urlSuffix), nil
	case "onomeo":
		return NewOnomeoModel(baseURL, urlSuffix), nil
	case "synap":
		return NewSynapModel(baseURL, urlSuffix), nil
	case "wiro ai":
		return NewWiroModel(baseURL, urlSuffix), nil
	case "crusoe":
		return NewCrusoeModel(baseURL, urlSuffix), nil
	case "martllm":
		return NewMartLLMModel(baseURL, urlSuffix), nil
	case "hopbase":
		return NewHopBaseModel(baseURL, urlSuffix), nil
	case "greennode":
		return NewGreenNodeModel(baseURL, urlSuffix), nil
	case "morse":
		return NewMorseModel(baseURL, urlSuffix), nil
	case "scaleway":
		return NewScalewayModel(baseURL, urlSuffix), nil
	case "teamorouter":
		return NewTeamoRouterModel(baseURL, urlSuffix), nil
	case "straitly":
		return NewStraitlyModel(baseURL, urlSuffix), nil
	case "sarvam":
		return NewSarvamModel(baseURL, urlSuffix), nil
	case "uncensoredlabs":
		return NewUncensoredLabsModel(baseURL, urlSuffix), nil
	case "lunomi":
		return NewLunomiModel(baseURL, urlSuffix), nil
	case "ruapi":
		return NewRuAPIModel(baseURL, urlSuffix), nil
	case "vuto":
		return NewVutoModel(baseURL, urlSuffix), nil
	case "infer":
		return NewInferModel(baseURL, urlSuffix), nil
	case "atmorouter":
		return NewAtmoRouterModel(baseURL, urlSuffix), nil
	case "amd token lab":
		return NewAMDTokenLabModel(baseURL, urlSuffix), nil
	case "bf16":
		return NewBF16Model(baseURL, urlSuffix), nil
	case "airub":
		return NewAirubModel(baseURL, urlSuffix), nil
	case "flatkey":
		return NewFlatkeyModel(baseURL, urlSuffix), nil
	case "quicksilver pro":
		return NewQuickSilverProModel(baseURL, urlSuffix), nil
	default:
		return NewDummyModel(baseURL, urlSuffix), nil
	}
}
