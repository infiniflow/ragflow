---
sidebar_position: 3
title: Connect an External MCP Server to RAGFlow
sidebar_label: Connect an External MCP Server to RAGFlow
slug: /connect_external_mcp_server
sidebar_custom_props:
  categoryIcon: LucideCable
---

# Connect an External MCP Server to RAGFlow

Connect an external MCP server to RAGFlow to make its tools available to RAGFlow Agents.

RAGFlow supports MCP servers using **Streamable HTTP** or **SSE**. After an MCP server is added successfully, RAGFlow discovers the tools exposed by the server and makes them available for Agent workflows.

## Prepare the MCP server

Before adding an MCP server to RAGFlow, make sure that the server is running and identify the transport it provides.

RAGFlow supports the following MCP server types:

* **Streamable HTTP**, for example:

  ```text
  https://example.com/mcp
  ```

* **SSE**, for example:

  ```text
  https://example.com/sse
  ```

Streamable HTTP is recommended when supported by the MCP server. SSE is retained for compatibility with MCP servers that use the older transport.

RAGFlow does not directly connect to MCP servers that use `stdio`. To use a `stdio`-based MCP server, expose it through a gateway or another service that provides an SSE or Streamable HTTP endpoint.

## Add an MCP server to RAGFlow

1. Log in to RAGFlow.
2. Open **Integrations > MCP** and click **Add MCP**.
3. Configure the MCP server.
4. Refresh **Tools available** to test the connection and discover tools.
5. Click **Save**.

| Field               | Description                                                                       | Example                   |
|---------------------|-----------------------------------------------------------------------------------|---------------------------|
| Name                | A name containing letters, numbers, underscores, or hyphens (up to 64 characters) | `web_search_tools`        |
| URL                 | The complete MCP endpoint                                                         | `https://example.com/mcp` |
| Server type         | The transport provided by the MCP server                                          | `streamable-http`         |
| Authorization Token | Optional token sent as `Authorization: Bearer <token>`                            | The server's token        |

The **Server type** must match the transport exposed by the MCP server:

```text
streamable-http
```

or:

```text
sse
```

If the MCP server does not require authentication, leave **Authorization Token** empty. The manual form does not expose arbitrary headers, variables, or a description field. For another authentication scheme or custom headers, use a JSON import with a string-to-string `headers` object, as shown in the example below.

When the server supports bearer authentication, keep the URL free of credentials and put the key in **Authorization Token**. RAGFlow's own MCP endpoint uses this header; query-string keys do not authenticate it. Existing third-party query-authentication URLs remain supported because their authentication requirements depend on the server. Ordinary MCP configuration responses mask the authorization token, and unchanged edits and connection tests reuse the saved value server-side. Explicit configuration downloads include credentials so they can be imported again.

Make sure that the path in **URL** matches the endpoint actually exposed by the MCP server. For example, a Streamable HTTP server commonly uses `/mcp`, while an SSE server commonly uses `/sse`.

RAGFlow keeps **Save** disabled until the current connection settings have been tested successfully and at least one tool has been discovered. If you change the URL, server type, or authorization token, test the connection again before saving.

## Connection requirements

RAGFlow validates the endpoint before connecting:

- The URL must use `http://` or `https://` and contain a host. `stdio://` is not supported.
- By default, every address returned by DNS must be publicly routable. Loopback, private, link-local, reserved, Docker-network, and other non-public addresses are rejected.
- The Go MCP client connects to the validated address directly and does not use HTTP proxy environment variables.

To connect to self-hosted MCP endpoints on private or Docker networks, set `ALLOW_ANY_HOST=true` in the RAGFlow backend environment and restart the backend. This shared setting also permits private database and connector hosts. Accepted true values are `1`, `true`, `yes`, and `on` (case-insensitive, with surrounding whitespace ignored). HTTP/HTTPS scheme validation, DNS resolution, and connection pinning remain enabled.

## Forward request headers to MCP servers

An Agent run can forward selected headers of the RAGFlow API request that started it to every MCP server the run calls, so a self-hosted MCP server receives request-scoped context without hard-coding it in the server configuration.

Set `MCP_FORWARD_HEADERS` in the RAGFlow backend environment to a comma separated list of header names and restart the backend:

```text
MCP_FORWARD_HEADERS=X-Request-UserData, X-Request-Id
```

* Forwarding is off when the variable is unset. Header names are matched case-insensitively.
* `Authorization`, `Cookie`, `Host`, `Content-Type`, and other connection or credential headers are always dropped, even when listed.
* The headers are sent on tool discovery and on every tool call of that run, including the tools a sub-agent calls.
* Forwarding applies to agent runs only. Server management, connection previews, imports, ontology actions and the public agent webhook keep their configured headers, so an address chosen by the caller never receives these values and the stored tool catalogue stays the same for every reader.
* Whoever can edit an MCP server record decides where a run's forwarded headers go. Grant that permission only to operators you trust with the header's value; a run cannot tell that the endpoint behind a record changed.
* A successful connection preview does not prove that a forwarding-enabled run will connect. The preview carries configured headers only, so a plain-`http://` server can pass preview and still be refused when a run forwards a value to it. Verify such an integration with representative run traffic, or serve it over `https://`.
* A bulk import reports each entry on its own. An entry refused by these rules is listed as failed while the remaining entries are still created, so fix the rejected entry and re-import it rather than the whole file.
* A header configured on the MCP server itself takes priority: a forwarded value never overwrites it.
* An MCP endpoint must use `https://`; header-bearing requests to `http://` are refused during tool discovery and during tool calls, so put a TLS-terminating proxy in front of a private MCP server that only listens on plain HTTP.
* Values are copied verbatim and are not verified against the authenticated caller. Enable this only when a trusted gateway sets the header, and have the MCP server treat it as caller-supplied context rather than as proof of identity.

## Troubleshoot a failed connection

| Symptom                                        | What to check                                                                                                                                                                |
|------------------------------------------------|------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `Invalid MCP url` or a disallowed-scheme error | Use a complete `http://` or `https://` endpoint with the correct `/mcp` or `/sse` path.                                                                                      |
| `URL resolves to a non-public address`         | Check DNS from the RAGFlow backend environment. Public hostnames are also rejected if any result is private or synthetic. Proxy tools in Fake-IP mode can cause this result. |
| Connection or discovery timeout                | Check outbound network access, the selected transport, endpoint path, and server availability. The default discovery timeout is 10 seconds.                                  |
| Authentication failure                         | Verify the token, or import string-valued custom headers when the server does not use a Bearer token.                                                                        |
| Save remains disabled                          | Test the current settings again and confirm that the server advertises at least one tool.                                                                                    |
| Headers refused over cleartext `http`          | The endpoint is `http://` while the server has configured headers or the run forwards headers. Use `https://`, or a TLS-terminating proxy in front of the MCP server.        |

## Example: add Parallel Search MCP tools

[Parallel Search MCP](https://docs.parallel.ai/integrations/mcp/search-mcp) provides `web_search` and `web_fetch` tools. Save the repository's [example configuration](https://github.com/infiniflow/ragflow/blob/main/example/mcp/parallel_search.json) as a JSON file:

```json
{
  "mcpServers": {
    "parallel-search": {
      "type": "streamable-http",
      "url": "https://search.parallel.ai/mcp",
      "headers": {
        "User-Agent": "ragflow"
      }
    }
  }
}
```

Open **Integrations → MCP** and import the file. RAGFlow discovers the server's tools during import. The example has no authorization token. If you enter the connection manually, select **Streamable HTTP** and leave **Authorization Token** empty.

In an **Agent** component, add the imported tools from `parallel-search` and enable `web_search` or `web_fetch` as needed. Importing a server does not automatically make its tools the agent's default search tool.

Check that discovery returns both tool names. Then inspect an agent run's tool calls to confirm it selected one. If connection fails, check the transport, outbound access to `search.parallel.ai`, and configured headers. Queries, requested URLs, and request context sent through these tools reach Parallel; review its [privacy policy](https://parallel.ai/privacy-policy) before sending sensitive content.

For other MCP servers, use their documented URL, transport, and authentication. Imported `headers` must be an object with string names and string values. Keep real credentials out of committed configuration files.
