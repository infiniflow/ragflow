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
2. Click your profile picture in the upper-right corner and open **User settings**.
3. Open **MCP**.
4. Click **Add MCP**.
5. Configure the MCP server.
6. Click the refresh button in **Tools available** to test the connection and discover tools.
7. After the test succeeds and the discovered tools appear, click **Save**.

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

## Troubleshoot a failed connection

| Symptom                                        | What to check                                                                                                                                                                |
|------------------------------------------------|------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `Invalid MCP url` or a disallowed-scheme error | Use a complete `http://` or `https://` endpoint with the correct `/mcp` or `/sse` path.                                                                                      |
| `URL resolves to a non-public address`         | Check DNS from the RAGFlow backend environment. Public hostnames are also rejected if any result is private or synthetic. Proxy tools in Fake-IP mode can cause this result. |
| Connection or discovery timeout                | Check outbound network access, the selected transport, endpoint path, and server availability. The default discovery timeout is 10 seconds.                                  |
| Authentication failure                         | Verify the token, or import string-valued custom headers when the server does not use a Bearer token.                                                                        |
| Save remains disabled                          | Test the current settings again and confirm that the server advertises at least one tool.                                                                                    |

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

Open **User settings → MCP** and import the file. RAGFlow discovers the server's tools during import. The example has no authorization token. If you enter the connection manually, select **Streamable HTTP** and leave **Authorization Token** empty.

In an **Agent** component, add the imported tools from `parallel-search` and enable `web_search` or `web_fetch` as needed. Importing a server does not automatically make its tools the agent's default search tool.

Check that discovery returns both tool names. Then inspect an agent run's tool calls to confirm it selected one. If connection fails, check the transport, outbound access to `search.parallel.ai`, and configured headers. Queries, requested URLs, and request context sent through these tools reach Parallel; review its [privacy policy](https://parallel.ai/privacy-policy) before sending sensitive content.

For other MCP servers, use their documented URL, transport, and authentication. Imported `headers` must be an object with string names and string values. Keep real credentials out of committed configuration files.

## Example: connect an operator-hosted search and page reader

Use this setup when your team runs its own [WebRouter HTTP server](https://docs.webrouter.net/mcp-server#serve-over-http-for-a-team) and wants an agent to find a public source, then read that same page. Queries and selected URLs reach the search and extraction providers used by the server.

1. Start WebRouter in an isolated environment with a fresh home and working directory, the server access token, and no inherited credentials or environment-file paths. Set `WEB_ROUTER_MCP_TOOLS=search,extract` to expose only those tools. Set `WEB_ROUTER_MCP_CWD_ENV=off`, `WEB_ROUTER_MCP_REMEMBERED_ENV=off`, and `WEB_ROUTER_MCP_LOAD_ENV=off` for keyless operation.
2. In **Add MCP**, select **Streamable HTTP** and enter the server's HTTPS endpoint, including `/mcp`. Use the server's `WEB_ROUTER_MCP_TOKEN` value in **Authorization Token**. This token authenticates RAGFlow to the server. RAGFlow requires HTTPS for tool calls that send credentials. The endpoint must be reachable from the RAGFlow backend under its existing [connection policy](#connection-requirements).
3. Refresh **Tools available** and check that only `search` and `extract` appear. Save the server and enable both tools on an **Agent** component.
4. Ask the agent to find the official Python `pathlib` reference and read the page it finds. In the tool calls, compare the URL returned by `search` with the URL passed to `extract`. A matching URL and page content confirm that the agent read the selected source.
