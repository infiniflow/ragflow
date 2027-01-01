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

import {
  DefaultCanvasBackground,
  parseCanvasBackground,
} from '@/components/canvas/canvas-background';
import { withChunkerImageDefaults } from '@/components/chunker-image-schema';
import type { IAgentForm } from '@/interfaces/database/agent';
import {
  CanvasBackgroundSetting,
  RAGFlowNodeType,
} from '@/interfaces/database/agent';
import type {} from '@redux-devtools/extension';
import {
  Connection,
  Edge,
  EdgeChange,
  EdgeMouseHandler,
  OnConnect,
  OnEdgesChange,
  OnNodesChange,
  OnSelectionChangeFunc,
  OnSelectionChangeParams,
  addEdge,
  applyEdgeChanges,
  applyNodeChanges,
} from '@xyflow/react';
import humanId from 'human-id';
import {
  cloneDeep,
  differenceWith,
  intersectionWith,
  get as lodashGet,
  set as lodashSet,
  omit,
} from 'lodash';
import { create } from 'zustand';
import { devtools } from 'zustand/middleware';
import { immer } from 'zustand/middleware/immer';
import { NodeHandleId, Operator, SwitchElseTo } from './constant';
import {
  duplicateNodeForm,
  generateDuplicateNode,
  generateNodeNamesWithIncreasingIndex,
  getAgentNodeTools,
  getOperatorIndex,
  isEdgeEqual,
  mapEdgeMouseEvent,
} from './utils';
import { deleteAllDownstreamAgentsAndTool } from './utils/delete-node';
import {
  CollapsedBottomHandles,
  filterBottomSubtreeNodeIds,
  filterCollapsedHiddenIds,
  toggleCollapsedBottomHandle,
} from './utils/filter-downstream-nodes';

type IAgentTool = IAgentForm['tools'][number];

const collectDescendantNodeIds = (
  nodes: RAGFlowNodeType[],
  rootId: string,
): string[] => {
  const descendantNodeIds: string[] = [];
  const queue = [rootId];

  while (queue.length > 0) {
    const currentNodeId = queue.shift();
    if (!currentNodeId) {
      continue;
    }

    const childNodeIds = nodes
      .filter((node) => node.parentId === currentNodeId)
      .map((node) => node.id);

    childNodeIds.forEach((nodeId) => {
      if (!descendantNodeIds.includes(nodeId)) {
        descendantNodeIds.push(nodeId);
        queue.push(nodeId);
      }
    });
  }

  return descendantNodeIds;
};

const collectAgentAttachmentNodeIds = (
  nodes: RAGFlowNodeType[],
  edges: Edge[],
  rootNodeIds: string[],
) => {
  const attachedNodeIds: string[] = [];

  rootNodeIds.forEach((nodeId) => {
    const node = nodes.find((item) => item.id === nodeId);
    if (node?.data?.label !== Operator.Agent) {
      return;
    }

    const { downstreamAgentAndToolNodeIds } = deleteAllDownstreamAgentsAndTool(
      nodeId,
      edges,
    );

    downstreamAgentAndToolNodeIds.forEach((attachedNodeId) => {
      if (!attachedNodeIds.includes(attachedNodeId)) {
        attachedNodeIds.push(attachedNodeId);
      }
    });
  });

  return attachedNodeIds;
};

export const collectDeletionNodeIds = (
  nodes: RAGFlowNodeType[],
  edges: Edge[],
  rootId: string,
): string[] => {
  const deletedNodeIds = [rootId, ...collectDescendantNodeIds(nodes, rootId)];
  const attachedNodeIds = collectAgentAttachmentNodeIds(
    nodes,
    edges,
    deletedNodeIds,
  );

  attachedNodeIds.forEach((nodeId) => {
    if (!deletedNodeIds.includes(nodeId)) {
      deletedNodeIds.push(nodeId);
    }
  });

  return deletedNodeIds;
};

export const removeEdgesForNodeIds = (edges: Edge[], nodeIds: string[]) => {
  const nodeIdSet = new Set(nodeIds);

  return edges.filter(
    (edge) => !nodeIdSet.has(edge.source) && !nodeIdSet.has(edge.target),
  );
};

interface GetAgentToolByIdFunc {
  (id: string): IAgentTool | undefined;
  (id: string, agentNode: RAGFlowNodeType): IAgentTool | undefined;
  (id: string, agentNodeId: string): IAgentTool | undefined;
}

interface UpdateAgentToolByIdFunc {
  (agentNode: RAGFlowNodeType, id: string, value?: Partial<IAgentTool>): void;
  (agentNodeId: string, id: string, value?: Partial<IAgentTool>): void;
}

export type RFState = {
  nodes: RAGFlowNodeType[];
  edges: Edge[];
  selectedNodeIds: string[];
  selectedEdgeIds: string[];
  // Collapsed bottom handles per node: nodeId -> collapsed handle ids
  collapsedBottomHandles: CollapsedBottomHandles;
  clickedNodeId: string; // currently selected node
  clickedToolId: string; // currently selected tool id
  // Set by the canvas checklist to focus a node from outside the canvas
  // (select + center, and open its form unless the issue is an orphan step);
  // consumed and cleared by AgentCanvas. The nonce retriggers the effect when
  // the same node is focused twice in a row.
  nodeFocusRequest: {
    nodeId: string;
    toolId?: string;
    openForm: boolean;
    nonce: number;
  } | null;
  requestNodeFocus: (
    nodeId: string,
    options?: { toolId?: string; openForm?: boolean },
  ) => void;
  clearNodeFocusRequest: () => void;
  onNodesChange: OnNodesChange<RAGFlowNodeType>;
  onEdgesChange: OnEdgesChange;
  onEdgeMouseEnter?: EdgeMouseHandler<Edge>;
  /** This event handler is called when mouse of a user leaves an edge */
  onEdgeMouseLeave?: EdgeMouseHandler<Edge>;
  onConnect: OnConnect;
  setNodes: (nodes: RAGFlowNodeType[]) => void;
  setEdges: (edges: Edge[]) => void;
  setEdgesByNodeId: (nodeId: string, edges: Edge[]) => void;
  updateNodeForm: (
    nodeId: string,
    values: any,
    path?: (string | number)[],
  ) => RAGFlowNodeType[];
  replaceNodeForm: (nodeId: string, values: any) => void;
  onSelectionChange: OnSelectionChangeFunc;
  addNode: (nodes: RAGFlowNodeType) => void;
  getNode: (id?: string | null) => RAGFlowNodeType | undefined;
  updateNode: (node: RAGFlowNodeType) => void;
  addEdge: (connection: Connection) => void;
  getEdge: (id: string) => Edge | undefined;
  updateFormDataOnConnect: (connection: Connection) => void;
  updateSwitchFormData: (
    source: string,
    sourceHandle?: string | null,
    target?: string | null,
    isConnecting?: boolean,
  ) => void;
  duplicateNode: (id: string, name: string) => void;
  duplicateIterationNode: (id: string, name: string) => void;
  deleteEdge: () => void;
  deleteEdgeById: (id: string) => void;
  deleteNodeById: (id: string) => void;
  deleteAgentDownstreamNodesById: (id: string) => void;
  deleteAgentToolNodeById: (id: string) => void;
  deleteIterationNodeById: (id: string) => void;
  findNodeByName: (operatorName: Operator) => RAGFlowNodeType | undefined;
  updateMutableNodeFormItem: (id: string, field: string, value: any) => void;
  getOperatorTypeFromId: (id?: string | null) => string | undefined;
  getParentIdById: (id?: string | null) => string | undefined;
  updateNodeName: (id: string, name: string) => void;
  generateNodeName: (name: string) => string;
  generateAgentToolId: (prefix: string) => string;
  getAllAgentTools: () => IAgentTool[];
  getAgentToolById: GetAgentToolByIdFunc;
  updateAgentToolById: UpdateAgentToolByIdFunc;
  setClickedNodeId: (id?: string) => void;
  setClickedToolId: (id?: string) => void;
  findUpstreamNodeById: (id?: string | null) => RAGFlowNodeType | undefined;
  deleteEdgesBySourceAndSourceHandle: (
    source: string,
    sourceHandle: string,
  ) => void; // Deleting a condition of a classification operator will delete the related edge
  findAgentToolNodeById: (id: string | null) => string | undefined;
  selectNodeIds: (nodeIds: string[]) => void;
  toggleBottomCollapse: (nodeId: string, handleId: NodeHandleId) => void;
  hasDownstreamNode: (nodeId: string) => boolean;
  hasUpstreamNode: (nodeId: string) => boolean;
  // Nodes whose form the user has actually edited this session. The save gate
  // only validates these, so a node carrying stale DSL from an older version
  // never blocks a save the user did not cause.
  editedNodeFormIds: string[];
  markNodeFormEdited: (nodeId: string) => void;
  canvasBackground: CanvasBackgroundSetting;
  // Last background applied from a fetched DSL. A detail refresh adopts the
  // server value only while the editor still matches it, so a newer local
  // choice is not painted over.
  canvasBackgroundServer: CanvasBackgroundSetting;
  // Local edits are counted, not compared by value. Choosing the previous
  // server color again is still a local edit until that edit is acknowledged.
  canvasBackgroundEdit: number;
  canvasBackgroundAck: number;
  // Bumped when the canvas id changes and the store is emptied. An in-flight
  // background save from the previous canvas must not PUT that empty store.
  canvasLoadEpoch: number;
  // Set to canvasLoadEpoch once a fetched graph replaces that empty store.
  // Equal epochs mean the editor is showing a loaded canvas, even if the user
  // has deleted every node.
  canvasAppliedEpoch: number;
  markCanvasApplied: () => void;
  setCanvasBackground: (next: CanvasBackgroundSetting) => void;
  resetCanvasBackground: () => void;
  adoptServerCanvasBackground: (next: CanvasBackgroundSetting) => void;
  acknowledgeCanvasBackground: (edit: number) => void;
  // Puts a save that is still in flight back on screen without counting a new
  // edit. Returns false when a newer local edit already owns the store.
  holdSubmittedCanvasBackground: (
    next: CanvasBackgroundSetting,
    edit: number,
  ) => boolean;
};

// this is our useStore hook that we can use in our components to get parts of the store and call actions
const useGraphStore = create<RFState>()(
  devtools(
    immer((set, get) => ({
      nodes: [] as RAGFlowNodeType[],
      edges: [] as Edge[],
      selectedNodeIds: [] as string[],
      selectedEdgeIds: [] as string[],
      collapsedBottomHandles: {} as CollapsedBottomHandles,
      clickedNodeId: '',
      clickedToolId: '',
      editedNodeFormIds: [] as string[],
      canvasBackground: DefaultCanvasBackground,
      canvasBackgroundServer: DefaultCanvasBackground,
      canvasBackgroundEdit: 0,
      canvasBackgroundAck: 0,
      canvasLoadEpoch: 0,
      canvasAppliedEpoch: 0,
      markCanvasApplied: () => {
        set((state) => {
          state.canvasAppliedEpoch = state.canvasLoadEpoch;
        });
      },
      setCanvasBackground: (next: CanvasBackgroundSetting) => {
        set({
          canvasBackground: parseCanvasBackground(next),
          canvasBackgroundEdit: (get().canvasBackgroundEdit ?? 0) + 1,
        });
      },
      resetCanvasBackground: () => {
        set((state) => {
          state.canvasBackground = DefaultCanvasBackground;
          state.canvasBackgroundServer = DefaultCanvasBackground;
          state.canvasBackgroundEdit = 0;
          state.canvasBackgroundAck = 0;
          state.canvasLoadEpoch += 1;
        });
      },
      adoptServerCanvasBackground: (next: CanvasBackgroundSetting) => {
        const parsed = parseCanvasBackground(next);
        const edit = get().canvasBackgroundEdit ?? 0;
        const ack = get().canvasBackgroundAck ?? 0;
        if (edit === ack) {
          set({
            canvasBackground: parsed,
            canvasBackgroundServer: parsed,
          });
          return;
        }
        set({ canvasBackgroundServer: parsed });
      },
      acknowledgeCanvasBackground: (edit: number) => {
        if ((get().canvasBackgroundEdit ?? 0) !== edit) return;
        set({
          canvasBackgroundAck: edit,
          canvasBackgroundServer: get().canvasBackground,
        });
      },
      holdSubmittedCanvasBackground: (next, edit) => {
        const currentEdit = get().canvasBackgroundEdit ?? 0;
        if (currentEdit !== 0 && currentEdit !== edit) return false;
        set({
          canvasBackground: parseCanvasBackground(next),
          canvasBackgroundEdit: edit,
        });
        return true;
      },
      markNodeFormEdited: (nodeId: string) => {
        if (get().editedNodeFormIds.includes(nodeId)) {
          return;
        }
        set((state) => {
          state.editedNodeFormIds.push(nodeId);
        });
      },
      onNodesChange: (changes) => {
        set({
          nodes: applyNodeChanges(changes, get().nodes),
        });
      },
      onEdgesChange: (changes: EdgeChange[]) => {
        set({
          edges: applyEdgeChanges(changes, get().edges),
        });
      },
      onEdgeMouseEnter: (_event, edge) => {
        const { edges, setEdges } = get();
        const edgeId = edge.id;

        // Updates edge
        setEdges(mapEdgeMouseEvent(edges, edgeId, true));
      },
      onEdgeMouseLeave: (_event, edge) => {
        const { edges, setEdges } = get();
        const edgeId = edge.id;

        // Updates edge
        setEdges(mapEdgeMouseEvent(edges, edgeId, false));
      },
      onConnect: (connection: Connection) => {
        const { updateFormDataOnConnect } = get();
        const newEdges = addEdge(connection, get().edges);
        set({
          edges: newEdges,
        });
        updateFormDataOnConnect(connection);
      },
      onSelectionChange: ({ nodes, edges }: OnSelectionChangeParams) => {
        set({
          selectedEdgeIds: edges.map((x) => x.id),
          selectedNodeIds: nodes.map((x) => x.id),
        });
      },
      setNodes: (nodes: RAGFlowNodeType[]) => {
        set({ nodes });
      },
      setEdges: (edges: Edge[]) => {
        set({ edges });
      },
      setEdgesByNodeId: (nodeId: string, currentDownstreamEdges: Edge[]) => {
        const { edges, setEdges } = get();
        // the previous downstream edge of this node
        const previousDownstreamEdges = edges.filter(
          (x) => x.source === nodeId,
        );
        const isDifferent =
          previousDownstreamEdges.length !== currentDownstreamEdges.length ||
          !previousDownstreamEdges.every((x) =>
            currentDownstreamEdges.some(
              (y) =>
                y.source === x.source &&
                y.target === x.target &&
                y.sourceHandle === x.sourceHandle,
            ),
          ) ||
          !currentDownstreamEdges.every((x) =>
            previousDownstreamEdges.some(
              (y) =>
                y.source === x.source &&
                y.target === x.target &&
                y.sourceHandle === x.sourceHandle,
            ),
          );

        const intersectionDownstreamEdges = intersectionWith(
          previousDownstreamEdges,
          currentDownstreamEdges,
          isEdgeEqual,
        );
        if (isDifferent) {
          // other operator's edges
          const irrelevantEdges = edges.filter((x) => x.source !== nodeId);
          // the added downstream edges
          const selfAddedDownstreamEdges = differenceWith(
            currentDownstreamEdges,
            intersectionDownstreamEdges,
            isEdgeEqual,
          );
          setEdges([
            ...irrelevantEdges,
            ...intersectionDownstreamEdges,
            ...selfAddedDownstreamEdges,
          ]);
        }
      },
      addNode: (node: RAGFlowNodeType) => {
        set({ nodes: get().nodes.concat(node) });
      },
      updateNode: (node) => {
        const { nodes } = get();
        const nextNodes = nodes.map((x) => {
          if (x.id === node.id) {
            return node;
          }
          return x;
        });
        set({ nodes: nextNodes });
      },
      getNode: (id?: string | null) => {
        // console.log('getNode', id, get().nodes);
        return get().nodes.find((x) => x.id === id);
      },
      getOperatorTypeFromId: (id?: string | null) => {
        return get().getNode(id)?.data?.label;
      },
      getParentIdById: (id?: string | null) => {
        return get().getNode(id)?.parentId;
      },
      addEdge: (connection: Connection) => {
        set({
          edges: addEdge(connection, get().edges),
        });
        //  TODO: This may not be reasonable. You need to choose between listening to changes in the form.
        get().updateFormDataOnConnect(connection);
      },
      getEdge: (id: string) => {
        return get().edges.find((x) => x.id === id);
      },
      updateFormDataOnConnect: (connection: Connection) => {
        const { getOperatorTypeFromId, updateSwitchFormData } = get();
        const { source, target, sourceHandle } = connection;
        const operatorType = getOperatorTypeFromId(source);
        if (source) {
          switch (operatorType) {
            case Operator.Switch: {
              updateSwitchFormData(source, sourceHandle, target, true);
              break;
            }
            default:
              break;
          }
        }
      },
      duplicateNode: (id: string, name: string) => {
        const { getNode, addNode, generateNodeName, duplicateIterationNode } =
          get();
        const node = getNode(id);

        if (node?.data.label === Operator.Iteration) {
          duplicateIterationNode(id, name);
          return;
        }

        addNode({
          ...(node || {}),
          data: {
            ...duplicateNodeForm(node?.data),
            name: generateNodeName(name),
          },
          ...generateDuplicateNode(node?.position, node?.data?.label),
        });
      },
      duplicateIterationNode: (id: string, name: string) => {
        const { getNode, generateNodeName, nodes } = get();
        const node = getNode(id);

        const iterationNode: RAGFlowNodeType = {
          ...(node || {}),
          data: {
            ...(node?.data || { label: Operator.Iteration, form: {} }),
            name: generateNodeName(name),
          },
          ...generateDuplicateNode(node?.position, node?.data?.label),
        };

        const children = nodes
          .filter((x) => x.parentId === node?.id)
          .map((x) => ({
            ...(x || {}),
            data: {
              ...duplicateNodeForm(x?.data),
              name: generateNodeName(x.data.name),
            },
            ...omit(generateDuplicateNode(x?.position, x?.data?.label), [
              'position',
            ]),
            parentId: iterationNode.id,
          }));

        set({ nodes: nodes.concat(iterationNode, ...children) });
      },
      deleteEdge: () => {
        const { edges, selectedEdgeIds } = get();
        set({
          edges: edges.filter((edge) =>
            selectedEdgeIds.every((x) => x !== edge.id),
          ),
        });
      },
      deleteEdgeById: (id: string) => {
        const { edges, getOperatorTypeFromId, updateSwitchFormData } = get();
        const currentEdge = edges.find((x) => x.id === id);

        if (currentEdge) {
          const { source, sourceHandle, target } = currentEdge;
          const operatorType = getOperatorTypeFromId(source);
          // After deleting the edge, set the corresponding field in the node's form field to undefined
          switch (operatorType) {
            // case Operator.Categorize:
            //   if (sourceHandle)
            //     updateNodeForm(source, undefined, [
            //       'category_description',
            //       sourceHandle,
            //       'to',
            //     ]);
            //   break;
            case Operator.Switch: {
              updateSwitchFormData(source, sourceHandle, target, false);
              break;
            }
            default:
              break;
          }
        }
        set({
          edges: edges.filter((edge) => edge.id !== id),
        });
      },
      deleteNodeById: (id: string) => {
        const {
          nodes,
          edges,
          getOperatorTypeFromId,
          deleteAgentDownstreamNodesById,
        } = get();
        if (getOperatorTypeFromId(id) === Operator.Agent) {
          deleteAgentDownstreamNodesById(id);
          return;
        }
        set({
          nodes: nodes.filter((node) => node.id !== id),
          edges: edges
            .filter((edge) => edge.source !== id)
            .filter((edge) => edge.target !== id),
        });
      },
      deleteAgentDownstreamNodesById: (id) => {
        const { edges, nodes } = get();

        const { downstreamAgentAndToolNodeIds, downstreamAgentAndToolEdges } =
          deleteAllDownstreamAgentsAndTool(id, edges);

        set({
          nodes: nodes.filter(
            (node) =>
              !downstreamAgentAndToolNodeIds.some((x) => x === node.id) &&
              node.id !== id,
          ),
          edges: edges.filter(
            (edge) =>
              edge.source !== id &&
              edge.target !== id &&
              !downstreamAgentAndToolEdges.some((x) => x.id === edge.id),
          ),
        });
      },
      deleteAgentToolNodeById: (id) => {
        const { edges, deleteEdgeById, deleteNodeById } = get();

        const edge = edges.find(
          (x) => x.source === id && x.sourceHandle === NodeHandleId.Tool,
        );

        if (edge) {
          deleteEdgeById(edge.id);
          deleteNodeById(edge.target);
        }
      },
      deleteIterationNodeById: (id: string) => {
        const {
          nodes,
          edges,
          selectedNodeIds,
          selectedEdgeIds,
          clickedNodeId,
        } = get();
        const deletedNodeIds = collectDeletionNodeIds(nodes, edges, id);
        const deletedNodeIdSet = new Set(deletedNodeIds);
        const remainingEdges = removeEdgesForNodeIds(edges, deletedNodeIds);
        const remainingEdgeIdSet = new Set(
          remainingEdges.map((edge) => edge.id),
        );

        set({
          nodes: nodes.filter((node) => !deletedNodeIdSet.has(node.id)),
          edges: remainingEdges,
          selectedNodeIds: selectedNodeIds.filter(
            (nodeId) => !deletedNodeIdSet.has(nodeId),
          ),
          selectedEdgeIds: selectedEdgeIds.filter((edgeId) =>
            remainingEdgeIdSet.has(edgeId),
          ),
          clickedNodeId: deletedNodeIdSet.has(clickedNodeId)
            ? ''
            : clickedNodeId,
        });
      },
      findNodeByName: (name: Operator) => {
        return get().nodes.find((x) => x.data.label === name);
      },
      updateNodeForm: (
        nodeId: string,
        values: any,
        path: (string | number)[] = [],
      ) => {
        set((state) => {
          const node = state.nodes.find((x) => x.id === nodeId);
          if (!node) {
            return;
          }
          const form = (node.data.form ??= {});
          // Deep clone to decouple from react-hook-form's internal values:
          // immer freezes the produced state, and RHF keeps mutating the same
          // nested references afterwards, which would throw on frozen arrays.
          if (path.length === 0) {
            Object.assign(form, cloneDeep(values));
          } else {
            lodashSet(form, path, cloneDeep(values));
          }
          // Merge updates cannot remove an option hidden by a parser change.
          const targets =
            node.data.label === Operator.Parser ? state.nodes : [node];
          for (const target of targets) {
            if (target.data.form?.image_strategy === undefined) continue;
            const next = withChunkerImageDefaults(
              target,
              state.nodes,
              state.edges,
            );
            if (next?.data.form?.image_strategy === undefined) {
              delete target.data.form.image_strategy;
            }
          }
        });

        return get().nodes;
      },
      replaceNodeForm(nodeId, values) {
        if (nodeId) {
          set((state) => {
            for (const node of state.nodes) {
              if (node.id === nodeId) {
                // See updateNodeForm for why the deep clone is needed.
                node.data.form = cloneDeep(values);
                break;
              }
            }
          });
        }
      },
      updateSwitchFormData: (source, sourceHandle, target, isConnecting) => {
        const { updateNodeForm, edges, getOperatorTypeFromId } = get();
        if (sourceHandle) {
          // A handle will connect to multiple downstream nodes
          const currentHandleTargets = edges
            .filter(
              (x) =>
                x.source === source &&
                x.sourceHandle === sourceHandle &&
                typeof x.target === 'string' &&
                getOperatorTypeFromId(x.target) !== Operator.Placeholder,
            )
            .map((x) => x.target);

          let targets: string[] = currentHandleTargets;
          if (target) {
            if (!isConnecting) {
              targets = currentHandleTargets.filter((x) => x !== target);
            }
          }

          if (sourceHandle === SwitchElseTo) {
            updateNodeForm(source, targets, [SwitchElseTo]);
          } else {
            const operatorIndex = getOperatorIndex(sourceHandle);
            if (operatorIndex) {
              updateNodeForm(source, targets, [
                'conditions',
                Number(operatorIndex) - 1, // The index is the conditions form index
                'to',
              ]);
            }
          }
        }
      },
      updateMutableNodeFormItem: (id: string, field: string, value: any) => {
        const { nodes } = get();
        const idx = nodes.findIndex((x) => x.id === id);
        if (idx) {
          lodashSet(nodes, [idx, 'data', 'form', field], value);
        }
      },
      updateNodeName: (id, name) => {
        if (id) {
          set((state) => {
            for (const node of state.nodes) {
              if (node.id === id) {
                node.data.name = name;
                break;
              }
            }
          });
        }
      },
      setClickedNodeId: (id?: string) => {
        set({ clickedNodeId: id });
      },
      nodeFocusRequest: null,
      requestNodeFocus: (nodeId, options) => {
        set({
          nodeFocusRequest: {
            nodeId,
            toolId: options?.toolId,
            openForm: options?.openForm ?? true,
            nonce: Date.now(),
          },
        });
      },
      clearNodeFocusRequest: () => {
        set({ nodeFocusRequest: null });
      },
      generateNodeName: (name: string) => {
        const { nodes } = get();

        return generateNodeNamesWithIncreasingIndex(name, nodes);
      },
      generateAgentToolId: (prefix: string) => {
        const allAgentToolIds = get()
          .getAllAgentTools()
          .map((t) => t.id || t.component_name);

        let id: string;

        // Loop for avoiding id collisions
        do {
          id = `${prefix}:${humanId()}`;
        } while (allAgentToolIds.includes(id));

        return id;
      },
      getAllAgentTools: () => {
        return get()
          .nodes.filter((n) => n?.data?.label === Operator.Agent)
          .flatMap((n) => n?.data?.form?.tools);
      },
      getAgentToolById: (
        id: string,
        nodeOrNodeId?: RAGFlowNodeType | string,
      ) => {
        // oxlint-disable-next-line eqeqeq
        const tools =
          nodeOrNodeId != null
            ? getAgentNodeTools(
                typeof nodeOrNodeId === 'string'
                  ? get().getNode(nodeOrNodeId)
                  : nodeOrNodeId,
              )
            : get().getAllAgentTools();

        // For backward compatibility
        return tools.find((t) => (t.id || t.component_name) === id);
      },
      updateAgentToolById: (
        nodeOrNodeId: RAGFlowNodeType | string,
        id: string,
        value?: Partial<IAgentTool>,
      ) => {
        const { getNode, updateNodeForm } = get();

        const agentNode =
          typeof nodeOrNodeId === 'string'
            ? getNode(nodeOrNodeId)
            : nodeOrNodeId;

        if (!agentNode) {
          return;
        }

        const toolIndex = getAgentNodeTools(agentNode).findIndex(
          (t) => (t.id || t.component_name) === id,
        );

        updateNodeForm(
          agentNode.id,
          {
            ...lodashGet(agentNode.data.form, ['tools', toolIndex], {}),
            ...(value ?? {}),
          },
          ['tools', toolIndex],
        );
      },
      setClickedToolId: (id?: string) => {
        set({ clickedToolId: id });
      },
      findUpstreamNodeById: (id) => {
        const { edges, getNode } = get();
        const edge = edges.find((x) => x.target === id);
        return getNode(edge?.source);
      },
      deleteEdgesBySourceAndSourceHandle: (source, sourceHandle) => {
        const { edges, setEdges } = get();
        setEdges(
          edges.filter(
            (edge) =>
              !(edge.source === source && edge.sourceHandle === sourceHandle),
          ),
        );
      },
      findAgentToolNodeById: (id) => {
        const { edges } = get();
        return edges.find(
          (edge) =>
            edge.source === id && edge.sourceHandle === NodeHandleId.Tool,
        )?.target;
      },
      selectNodeIds: (nodeIds) => {
        const { nodes, setNodes } = get();
        setNodes(
          nodes.map((node) => ({
            ...node,
            selected: nodeIds.includes(node.id),
          })),
        );
      },
      toggleBottomCollapse: (nodeId, handleId) => {
        const { edges, collapsedBottomHandles } = get();
        if (filterBottomSubtreeNodeIds(edges, nodeId, handleId).length === 0) {
          return;
        }
        const nextCollapsed = toggleCollapsedBottomHandle(
          collapsedBottomHandles,
          nodeId,
          handleId,
        );
        const { hiddenNodeIds, hiddenEdgeIds } = filterCollapsedHiddenIds(
          edges,
          nextCollapsed,
        );

        set((state) => {
          state.collapsedBottomHandles = nextCollapsed;
          for (const node of state.nodes) {
            if (hiddenNodeIds.has(node.id)) {
              node.hidden = true;
              node.selected = false;
            } else if (node.hidden) {
              node.hidden = false;
            }
          }
          for (const edge of state.edges) {
            if (hiddenEdgeIds.has(edge.id)) {
              edge.hidden = true;
              edge.selected = false;
            } else if (edge.hidden) {
              edge.hidden = false;
            }
          }
          state.selectedNodeIds = state.selectedNodeIds.filter(
            (x) => !hiddenNodeIds.has(x),
          );
          state.selectedEdgeIds = state.selectedEdgeIds.filter(
            (x) => !hiddenEdgeIds.has(x),
          );
        });
      },
      hasDownstreamNode: (nodeId) => {
        const { edges } = get();
        return edges.some((edge) => edge.source === nodeId);
      },
      hasUpstreamNode: (nodeId) => {
        const { edges } = get();
        return edges.some((edge) => edge.target === nodeId);
      },
    })),
    { name: 'graph', trace: true },
  ),
);

export default useGraphStore;
