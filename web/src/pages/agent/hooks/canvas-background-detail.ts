import { DSL } from '@/interfaces/database/agent';
import agentService from '@/services/agent-service';

type AgentDetailBody = {
  code?: number;
  data?: {
    dsl?: DSL;
  };
};

// Load the canvas that is leaving. The caller passes the DSL into the
// existing save. This read is not written into the detail cache or the
// graph store, so it cannot replace the canvas now on screen.
export async function loadDepartingCanvasDsl(
  agentId: string,
): Promise<DSL | undefined> {
  try {
    const response = (await agentService.getAgent(agentId)) as {
      data?: AgentDetailBody;
    };
    const body = response?.data;
    if (body?.code !== 0) return undefined;
    const dsl = body.data?.dsl;
    if (!dsl || typeof dsl !== 'object') return undefined;
    return dsl;
  } catch {
    return undefined;
  }
}
