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

const EmptyBeginInputs: BeginQuery[] = [];

export const useSendSessionMessage = (session?: IAgentLogResponse) => {
  const { setSessionId, sessionId, isNew } = useExploreUrlParams();

  const { data: canvasInfo } = useFetchAgent();

  const { id: canvasId } = useParams();

  const { createAgentSession } = useCreateAgentSession();

  const isCreatingSession = useRef(false);

  const [beginParameters, setBeginParameters] = useState<{
    sessionId?: string;
    inputs: BeginQuery[];
  }>();
  const beginParams =
    beginParameters && beginParameters.sessionId === sessionId
      ? beginParameters.inputs
      : EmptyBeginInputs;

  const activeSession =
    sessionId && session?.id === sessionId ? session : undefined;
  const workflow = activeSession?.agent_version_id
    ? activeSession.dsl
    : (canvasInfo?.dsl ?? activeSession?.dsl);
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

  const handleParametersOk = useCallback(
    (inputs: BeginQuery[]) => {
      setBeginParameters({ sessionId, inputs });
      hideParameterDialog();
    },
    [hideParameterDialog, sessionId],
  );

  const shouldShowParameterDialog = useCallback(() => {
    if (beginInputs.length > 0 && beginParams.length === 0) {
      showParameterDialog();
    }
  }, [beginInputs, beginParams, showParameterDialog]);

  // Resolves to false when the message was not sent, e.g. the session
  // created for it could not be created.
  const handlePressEnter = useCallback(async (): Promise<boolean> => {
    if (isCreatingSession.current) {
      return false;
    }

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
          name: sessionName,
        });

        exploreSessionId = result.id;

        setBeginParameters({ sessionId: result.id, inputs: beginParams });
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

    return handleSendPressEnter?.({ exploreSessionId }) ?? false;
  }, [
    addPrologue,
    beginParams,
    canvasId,
    createAgentSession,
    derivedMessages.length,
    handleSendPressEnter,
    isNew,
    prologue,
    sessionId,
    setSessionId,
    value,
  ]);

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
    handleParametersOk,
    beginInputs,
    shouldShowParameterDialog,
    setDerivedMessages,
  };
};
