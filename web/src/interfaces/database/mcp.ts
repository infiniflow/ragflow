/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

export interface IMcpServer {
  headers?: Record<string, string>;
  create_time?: number;
  create_date: string;
  description: null;
  id: string;
  name: string;
  server_type: string;
  tenant_id: string;
  user_id?: string;
  update_time?: number;
  update_date: string;
  url: string;
  variables: Record<string, any> & { tools?: IMCPToolObject };
  operator_permission: number;
  nickname?: string;
}

export type IMCPToolObject = Record<string, Omit<IMCPTool, 'name'>>;

export type IMCPToolRecord = Record<string, IMCPTool>;

export interface IMcpServerListResponse {
  mcp_servers: IMcpServer[];
  total: number;
}

export interface IMCPTool {
  annotations: null;
  description: string;
  enabled: boolean;
  inputSchema: InputSchema;
  name: string;
}

interface InputSchema {
  properties: Properties;
  required: string[];
  title: string;
  type: string;
}

interface Properties {
  symbol: ISymbol;
}

interface ISymbol {
  title: string;
  type: string;
}

export interface IExportedMcpServers {
  mcpServers: Record<string, IExportedMcpServer>;
}

export interface IExportedMcpServer {
  authorization_token: string;
  name: string;
  tool_configuration: Record<string, any>;
  type: string;
  url: string;
}
