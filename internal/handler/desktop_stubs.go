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

//go:build desktop

package handler

// Workflow, data-source connector and chat-channel handlers are not part of
// the desktop build. These empty types keep the shared Router shape compiling;
// the corresponding route registration helpers are no-ops on desktop.
type AgentHandler struct{}

type BotHandler struct{}

type ChatChannelHandler struct{}

type ComponentsHandler struct{}

type ConnectorHandler struct{}

// Ontology model/action and ABox retrieval endpoints are server-only. These
// empty types keep the shared router shape compiling while the route helpers
// are no-ops on desktop.
type OntologyModelHandler struct{}

type OntologyABoxRetrievalHandler struct{}

// agentChatCompletionsRequest is referenced by the community-edition
// AgentHandler stub methods; the real type lives in the excluded agent file.
type agentChatCompletionsRequest struct{}
