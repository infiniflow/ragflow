#
#  Copyright 2025 The InfiniFlow Authors. All Rights Reserved.
#
#  Licensed under the Apache License, Version 2.0 (the "License");
#  you may not use this file except in compliance with the License.
#  You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#
#  Unless required by applicable law or agreed to in writing, software
#  distributed under the License is distributed on an "AS IS" BASIS,
#  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
#  See the License for the specific language governing permissions and
#  limitations under the License.
#

from types import SimpleNamespace

from ragflow_sdk.modules.agent import Agent


def _agent(dsl):
    return Agent(SimpleNamespace(api_url="http://x", authorization_header={}), {"id": "a1", "dsl": dsl})


def test_agent_dsl_is_built_as_agent_dsl_with_defaults():
    agent = _agent({"components": {"begin": {}}})

    assert isinstance(agent.dsl, Agent.Dsl)
    assert agent.dsl.components.to_json() == {"begin": {}}
    # Fields the server omitted fall back to Agent.Dsl defaults instead of
    # raising AttributeError on a plain Base instance.
    assert agent.dsl.answer == []
    assert agent.dsl.graph["edges"] == [] and len(agent.dsl.graph["nodes"]) == 1
    assert agent.dsl.history == []
    assert agent.dsl.messages == []
    assert agent.dsl.path == []
    assert agent.dsl.reference == []


def test_agent_dsl_preserves_server_values():
    agent = _agent({"answer": ["hi"], "messages": [{"role": "user"}]})

    assert isinstance(agent.dsl, Agent.Dsl)
    assert agent.dsl.answer == ["hi"]
    assert agent.dsl.messages == [{"role": "user"}]


def test_agent_without_dsl_keeps_none():
    agent = Agent(SimpleNamespace(api_url="http://x", authorization_header={}), {"id": "a1"})

    assert agent.dsl is None
