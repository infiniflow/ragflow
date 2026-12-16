import { useListMcpServer } from '@/hooks/use-mcp-request';

export function useFindMcpById() {
  const { data } = useListMcpServer(undefined, true, undefined, false);

  const findMcpById = (id: string) =>
    data.mcp_servers.find((item) => item.id === id);

  return {
    findMcpById,
  };
}
