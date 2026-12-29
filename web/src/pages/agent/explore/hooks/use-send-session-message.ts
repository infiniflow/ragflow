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

import { AgentSessionSource } from '@/constants/agent';
import { useSetModalState } from '@/hooks/common-hooks';
import {
  useCreateAgentSession,
  useFetchAgent,
} from '@/hooks/use-agent-request';
import { IAgentLogResponse } from '@/interfaces/database/agent';
import { useSendAgentMessage } from '@/pages/agent/chat/use-send-agent-message';
import { buildBeginInputListFromObject } from '@/pages/agent/form/begin-form/utils';
import { BeginQuery } from '@/pages/agent/interface';
import { get, isEmpty } from 'lodash';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useParams } from 'react-router';
import { BeginId } from '../../constant';
import { useExploreUrlParams } from './use-explore-url-params';

const SessionNameLimit = 30;
const EmptyBeginInputs: BeginQuery[] = [];

export const useSendSessionMessage = (session?: IAgentLogResponse) => {
  const { setSessionId, sessionId, isNew } = useExploreUrlParams();

  const { data: canvasInfo } = useFetchAgent();

  const { id: canvasId } = useParams();

  const { createAgentSession } = useCreateAgentSession();

  const isCreatingSession = useRef(false);

  // A conversation that has no session yet is told apart by its "new" flag,
  // so the blank state and a new session do not share submitted inputs.
  const beginParamsOwner = sessionId ?? `new:${isNew ?? ''}`;
  const [beginParameters, setBeginParameters] = useState<{
    owner: string;
    inputs: BeginQuery[];
  }>();
  const beginParams =
    beginParameters?.owner === beginParamsOwner
      ? beginParameters.inputs
      : EmptyBeginInputs;

  const activeSession =
    sessionId && session?.id === sessionId ? session : undefined;
  const isEmbedSession = activeSession?.source === AgentSessionSource.EmbedWeb;
  // A selected session runs its own agent version, so its Begin inputs are
  // only known once the session detail has loaded.
  const workflow = sessionId
    ? activeSession
      ? activeSession.agent_version_id
        ? activeSession.dsl
        : (canvasInfo?.dsl ?? activeSession.dsl)
      : undefined
    : canvasInfo?.dsl;
  const beginNode = workflow?.graph?.nodes?.find((node) => node.id === BeginId);
  const prologue = get(beginNode, 'data.form.enablePrologue')
    ? get(beginNode, 'data.form.prologue')
    : undefined;

  const {
    visible: parameterDialogVisible,
    hideModal: hideParameterDialog,
    showModal: showParameterDialog,
  } = useSetModalState();

  const beginInputs = useMemo(
    () => buildBeginInputListFromObject(get(beginNode, 'data.form.inputs', {})),
    [beginNode],
  );

  // Begin inputs are kept for one session only, so any other session has to
  // collect them before its message goes out.
  const isBeginParamsMissing =
    !isEmbedSession &&
    beginInputs.length > 0 &&
    beginParameters?.owner !== beginParamsOwner;

  const {
    setDerivedMessages,
    addPrologue,
    derivedMessages,
    handlePressEnter: handleSendPressEnter,
    value,
    ...chatLogic
  } = useSendAgentMessage({
    beginParams,
    // Gate streamed output so a stream started in another session never
    // renders into the session the user switched to.
    activeSessionId: sessionId ?? '',
  });

  // Set while the dialog interrupts a send, so that submitting the inputs
  // resumes that send. A dialog opened to fill in the inputs ahead of time
  // leaves it unset.
  const pendingSendRef = useRef(false);

  const sendSessionMessage = useCallback(
    async (params: BeginQuery[]) => {
      if (
        prologue &&
        isEmpty(sessionId) &&
        !isNew &&
        derivedMessages.length === 0
      ) {
        addPrologue(prologue);
      }

      let exploreSessionId = sessionId;

      if (isEmpty(sessionId) && canvasId) {
        isCreatingSession.current = true;
        try {
          const sessionName = value?.trim() || 'New Session';
          const result = await createAgentSession({
            id: canvasId,
            name: Array.from(sessionName).slice(0, SessionNameLimit).join(''),
          });

          exploreSessionId = result.id;

          setBeginParameters({ owner: result.id, inputs: params });
          setSessionId(result.id, false);

          setTimeout(() => {
            isCreatingSession.current = false;
          }, 100);
        } catch (error) {
          isCreatingSession.current = false;
          console.error('Failed to create session:', error);
          return false;
        }
      }

      return (
        handleSendPressEnter?.({
          exploreSessionId,
          beginInputs: params.length > 0 ? params : undefined,
        }) ?? false
      );
    },
    [
      addPrologue,
      canvasId,
      createAgentSession,
      derivedMessages.length,
      handleSendPressEnter,
      isNew,
      prologue,
      sessionId,
      setSessionId,
      value,
    ],
  );

  // Resolves to false when the message was not sent, e.g. the Begin inputs
  // are still missing or the session created for it could not be created.
  const handlePressEnter = useCallback(async (): Promise<boolean> => {
    if (isCreatingSession.current) {
      return false;
    }

    if (isBeginParamsMissing) {
      pendingSendRef.current = true;
      showParameterDialog();
      return false;
    }

    return sendSessionMessage(beginParams);
  }, [
    beginParams,
    isBeginParamsMissing,
    sendSessionMessage,
    showParameterDialog,
  ]);

  const openParameterDialog = useCallback(() => {
    pendingSendRef.current = false;
    showParameterDialog();
  }, [showParameterDialog]);

  const handleParametersOk = useCallback(
    async (inputs: BeginQuery[]) => {
      const resumesSend = pendingSendRef.current;
      pendingSendRef.current = false;
      setBeginParameters({ owner: beginParamsOwner, inputs });
      hideParameterDialog();
      if (resumesSend) {
        await sendSessionMessage(inputs);
      }
    },
    [beginParamsOwner, hideParameterDialog, sendSessionMessage],
  );

  useEffect(() => {
    if (isNew && isEmpty(sessionId)) {
      setDerivedMessages([]);
    }
  }, [isNew, sessionId, setDerivedMessages]);

  useEffect(() => {
    if (prologue && isNew && isEmpty(sessionId)) {
      addPrologue(prologue);
    }
  }, [addPrologue, isNew, prologue, sessionId]);

  return {
    ...chatLogic,
    value,
    derivedMessages,
    handlePressEnter,
    canvasInfo,
    parameterDialogVisible,
    hideParameterDialog,
    handleParametersOk,
    openParameterDialog,
    beginInputs,
    beginParams,
    isBeginParamsMissing,
    isEmbedSession,
    setDerivedMessages,
  };
};
