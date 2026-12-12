import { memo } from 'react';
import useGraphStore from '../../store';
import { toolFormComponentName } from '../../utils/octen-tool-name';
import { ToolFormConfigMap } from './constant';
import MCPForm from './mcp-form';

const EmptyContent = () => <div></div>;

function ToolForm() {
  const clickedToolId = useGraphStore((state) => state.clickedToolId);
  const { getAgentToolById } = useGraphStore();
  const tool = getAgentToolById(clickedToolId);

  const ToolForm =
    ToolFormConfigMap[
      toolFormComponentName(
        tool?.component_name,
      ) as keyof typeof ToolFormConfigMap
    ] ??
    MCPForm ??
    EmptyContent;

  return (
    <section>
      <ToolForm key={clickedToolId}></ToolForm>
    </section>
  );
}

export default memo(ToolForm);
