import agentService from '@/services/agent-service';
import useGraphStore from '../store';
import { loadDepartingCanvasDsl } from './canvas-background-detail';

jest.mock('@/services/agent-service', () => ({
  __esModule: true,
  default: { getAgent: jest.fn() },
}));

const getAgent = agentService.getAgent as jest.Mock;
const freshDsl = {
  components: {},
  history: [],
  retrieval: [],
  globals: { 'sys.query': 'kept' },
  variables: { topic: { type: 'line', value: 'tax' } },
};

describe('loadDepartingCanvasDsl', () => {
  beforeEach(() => {
    getAgent.mockReset();
    useGraphStore.setState({
      nodes: [{ id: 'on-screen' } as never],
      canvasLoadEpoch: 4,
    });
  });

  it('returns the loaded dsl without writing it onto the live canvas', async () => {
    getAgent.mockResolvedValue({
      data: { code: 0, data: { dsl: freshDsl } },
    });

    await expect(loadDepartingCanvasDsl('agent-a')).resolves.toBe(freshDsl);

    expect(getAgent).toHaveBeenCalledWith('agent-a');
    expect(useGraphStore.getState().nodes).toEqual([{ id: 'on-screen' }]);
    expect(useGraphStore.getState().canvasLoadEpoch).toBe(4);
  });

  it('returns nothing when the read fails or has no dsl', async () => {
    getAgent.mockResolvedValueOnce({
      data: { code: 102, data: { dsl: freshDsl } },
    });
    await expect(loadDepartingCanvasDsl('agent-a')).resolves.toBeUndefined();

    getAgent.mockResolvedValueOnce({ data: { code: 0, data: {} } });
    await expect(loadDepartingCanvasDsl('agent-a')).resolves.toBeUndefined();

    getAgent.mockRejectedValueOnce(new Error('offline'));
    await expect(loadDepartingCanvasDsl('agent-a')).resolves.toBeUndefined();
  });
});
