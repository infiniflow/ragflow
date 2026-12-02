import { HomeCard } from '@/components/home-card';
import { MoreButton } from '@/components/more-button';
import { SharedBadge } from '@/components/shared-badge';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import { AgentCategory, FlowType } from '@/constants/agent';
import { FlowTypeConfig } from '@/constants/flow-type';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { useSidebarCollapse } from '@/layouts/components/app-sidebar/use-sidebar-collapse';
import { useCallback, useRef, useState } from 'react';
import { AgentListItemType, IFlow } from '@/interfaces/database/agent';
import { CanvasCategoryToFlowType } from './constant';
import { AgentDropdown } from './agent-dropdown';
import { useRenameAgent } from './use-rename-agent';
import { Tag } from 'lucide-react';

export type DatasetCardProps = {
  data: IFlow;
} & Pick<ReturnType<typeof useRenameAgent>, 'showAgentRenameModal'> & {
    showPrivilegeModal(): void;
  };

function AgentTypeIcon({
  data,
}: {
  data: IFlow & { type?: AgentListItemType };
}) {
  const flowType =
    data.type === AgentListItemType.CompilationTemplateGroup
      ? FlowType.Compiler
      : CanvasCategoryToFlowType[data.canvas_category ?? ''];

  const config = flowType ? FlowTypeConfig[flowType] : null;

  if (!config) {
    return null;
  }

  const Icon = config.icon;

  return (
    <Button variant={'ghost'} size={'sm'}>
      <Icon style={{ color: config.color }} />
    </Button>
  );
}

function AgentTags({ tags }: { tags?: string }) {
  const list = (tags || '')
    .split(',')
    .map((t) => t.trim())
    .filter(Boolean);
  const containerRef = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);

  if (list.length === 0) return null;

  const handleOpenChange = (isOpen: boolean) => {
    if (isOpen) {
      const el = containerRef.current;
      setOpen(el ? el.scrollHeight > el.clientHeight : false);
    } else {
      setOpen(false);
    }
  };

  return (
    <Tooltip open={open} onOpenChange={handleOpenChange}>
      <TooltipTrigger asChild>
        <div ref={containerRef} className="line-clamp-2 leading-6 mt-1">
          {list.map((tag) => (
            <Badge
              key={tag}
              variant="secondary"

              className="text-xs font-normal mr-1 space-x-1"
            >
              <Tag className="size-3" />
              <span>{tag}</span>
            </Badge>
          ))}
        </div>
      </TooltipTrigger>
      <TooltipContent>
        <div className="flex flex-wrap gap-1 max-w-[280px]">
          {list.map((tag) => (
            <Badge
              key={tag}
              variant="secondary"
              className="text-xs font-normal space-x-1"
            >
              <Tag className="size-3" />
              <span>{tag}</span>
            </Badge>
          ))}
        </div>
      </TooltipContent>
    </Tooltip>
  );
}

export function AgentCard({
  data,
  showAgentRenameModal,
  showPrivilegeModal,
}: DatasetCardProps) {
  const { navigateToAgent } = useNavigatePage();
  const { setCollapsed: setPrimarySidebarCollapsed } = useSidebarCollapse();

  const handleCardClick = useCallback(() => {
    setPrimarySidebarCollapsed(true);
    navigateToAgent(data.id, data.canvas_category as AgentCategory)();
  }, [
    data.canvas_category,
    data.id,
    navigateToAgent,
    setPrimarySidebarCollapsed,
  ]);

  return (
    <HomeCard
      testId="agent-card"
      data={{
        ...data,
        name: data.title,
        description: data.description || '',
        release_time: data.release_time,
      }}
      moreDropdown={
        <AgentDropdown
          showAgentRenameModal={showAgentRenameModal}
          agent={data}
          showPrivilegeModal={showPrivilegeModal}
        >
          <MoreButton />
        </AgentDropdown>
      }
      sharedBadge={
        <SharedBadge userId={data.user_id} ownerNickname={data.nickname}>
          {data.nickname}
        </SharedBadge>
      }
      onClick={handleCardClick}
      icon={<AgentTypeIcon data={data} />}
      extra={<AgentTags tags={data.tags} />}
      showReleaseTime
    />
  );
}
