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

// agentChatCompletionsRequest is referenced by the community-edition
// AgentHandler stub methods; the real type lives in the excluded agent file.
type agentChatCompletionsRequest struct{}
