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

import { IconFontFill } from '@/components/icon-font';
import { Button } from '@/components/ui/button';
import { Switch } from '@/components/ui/switch';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { IConnector } from '@/interfaces/database/dataset';
import { delSourceModal } from '@/pages/user-setting/data-source/component/delete-source-modal';
import { useDataSourceInfo } from '@/pages/user-setting/data-source/constant';
import { useDataSourceRebuild } from '@/pages/user-setting/data-source/hooks';
import { IDataSourceBase } from '@/pages/user-setting/data-source/interface';
import { Link, Settings, Unlink } from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import LinkDataSourceModal from './link-data-source-modal';

export type IDataSourceNodeProps = IConnector & {
  icon: React.ReactNode;
};

export interface ILinkDataSourceProps {
  data?: IConnector[];
  handleLinkOrEditSubmit?: (data: IDataSourceBase[] | undefined) => void;
  unbindFunc?: (item: DataSourceItemProps) => void;
  handleAutoParse?: (option: {
    source_id: string;
    isAutoParse: boolean;
  }) => void;
}

interface DataSourceItemProps extends IDataSourceNodeProps {
  itemRef?: React.Ref<HTMLDivElement>;
  openLinkModalFunc?: (open: boolean, data?: IDataSourceNodeProps) => void;
  unbindFunc?: (item: DataSourceItemProps) => void;
  handleAutoParse?: (option: {
    source_id: string;
    isAutoParse: boolean;
  }) => void;
}

const DataSourceItem = (props: DataSourceItemProps) => {
  const { dataSourceInfo } = useDataSourceInfo();
  const { t } = useTranslation();
  const {
    id,
    name,
    icon,
    source,
    auto_parse,
    unbindFunc,
    handleAutoParse,
    itemRef,
  } = props;

  const { navigateToDataSourceDetail } = useNavigatePage();
  const { handleRebuild } = useDataSourceRebuild();
  const toDetail = (id: string) => {
    navigateToDataSourceDetail(id);
  };

  return (
    <div
      ref={itemRef}
      className="flex items-center justify-between gap-1 px-2 h-10 rounded-md border group hover:bg-bg-card"
    >
      <div className="flex items-center gap-1">
        <div className="w-6 h-6 flex-shrink-0">{icon}</div>
        <div className="text-base text-text-primary">
          {dataSourceInfo[source]?.name ?? source}
        </div>
        <div>{name}</div>
      </div>
      <div className="flex items-center ">
        <div className="items-center gap-1 hidden mr-5 group-hover:flex">
          <div className="text-xs text-text-secondary">
            {t('knowledgeConfiguration.autoParse')}
          </div>
          <Switch
            checked={auto_parse === '1'}
            onCheckedChange={(isAutoParse) => {
              handleAutoParse?.({ source_id: id, isAutoParse });
            }}
          />
        </div>
        <Tooltip>
          <TooltipTrigger asChild>
            <Button
              variant={'transparent'}
              className="border-none hidden group-hover:block"
              type="button"
              onClick={() => {
                handleRebuild({ source_id: id });
              }}
            >
              <IconFontFill name="reparse" className="text-text-primary" />
            </Button>
          </TooltipTrigger>
          <TooltipContent>
            {t('knowledgeConfiguration.rebuildTip')}
          </TooltipContent>
        </Tooltip>
        <Tooltip>
          <TooltipTrigger asChild>
            <Button
              variant={'transparent'}
              className="border-none hidden group-hover:block"
              type="button"
              onClick={() => {
                toDetail(id);
              }}
            >
              <Settings />
            </Button>
          </TooltipTrigger>
          <TooltipContent>
            {t('knowledgeConfiguration.settings')}
          </TooltipContent>
        </Tooltip>
        <Tooltip>
          <TooltipTrigger asChild>
            <Button
              type="button"
              variant={'transparent'}
              className="border-none hidden group-hover:block"
              onClick={() => {
                delSourceModal({
                  data: props,
                  type: 'unlink',
                  dataSourceInfo: dataSourceInfo,
                  onOk: (data) => unbindFunc?.(data as DataSourceItemProps),
                });
              }}
            >
              <Unlink />
            </Button>
          </TooltipTrigger>
          <TooltipContent>
            {t('dataflowParser.unlinkSourceModalConfirmText')}
          </TooltipContent>
        </Tooltip>
      </div>
    </div>
  );
};

const LinkDataSource = (props: ILinkDataSourceProps) => {
  const {
    data,
    handleLinkOrEditSubmit: submit,
    unbindFunc,
    handleAutoParse,
  } = props;
  const { t } = useTranslation();
  const { dataSourceInfo } = useDataSourceInfo();
  const [openLinkModal, setOpenLinkModal] = useState(false);
  const itemRefs = useRef<Record<string, HTMLDivElement | null>>({});
  const prevIdsRef = useRef<string[]>([]);
  const linkedFromModalRef = useRef(false);

  const pipelineNode: IDataSourceNodeProps[] = useMemo(() => {
    if (data && data.length > 0) {
      return data.map((item) => {
        return {
          ...item,
          id: item?.id,
          name: item?.name,
          icon:
            dataSourceInfo[item?.source as keyof typeof dataSourceInfo]?.icon ||
            '',
        } as IDataSourceNodeProps;
      });
    }
    return [];
  }, [data, dataSourceInfo]);

  useEffect(() => {
    const ids = pipelineNode
      .map((item) => item.id)
      .filter((id): id is string => !!id);
    const prevIds = prevIdsRef.current;
    const newIds = ids.filter((id) => !prevIds.includes(id));
    prevIdsRef.current = ids;
    if (!linkedFromModalRef.current || newIds.length === 0) return;
    linkedFromModalRef.current = false;
    const lastNewId = newIds[newIds.length - 1];
    requestAnimationFrame(() => {
      itemRefs.current[lastNewId]?.scrollIntoView({
        behavior: 'smooth',
        block: 'nearest',
      });
    });
  }, [pipelineNode]);

  const openLinkModalFunc = (open: boolean, data?: IDataSourceNodeProps) => {
    console.log('open', open, data);
    setOpenLinkModal(open);
  };

  const handleLinkOrEditSubmit = (submitted: IDataSourceBase[] | undefined) => {
    console.log('handleLinkOrEditSubmit', submitted);
    const existingIds = new Set(
      (data ?? []).map((item) => item.id).filter(Boolean),
    );
    const hasNew = !!submitted?.some(
      (item) => !existingIds.has(item.id as string),
    );
    linkedFromModalRef.current = hasNew;
    submit?.(submitted);
    setOpenLinkModal(false);
  };

  return (
    <div className="flex flex-col gap-2">
      <section className="flex items-center justify-between gap-3">
        <div className="flex min-w-0 flex-col">
          <div className="text-base font-medium text-text-primary">
            {t('knowledgeConfiguration.dataSource')}
          </div>
          <div className="text-xs text-text-secondary">
            {t('knowledgeConfiguration.linkSourceSetTip')}
          </div>
        </div>
        <Button
          type="button"
          variant={'transparent'}
          className="shrink-0"
          onClick={() => {
            openLinkModalFunc?.(true);
          }}
        >
          <Link />
          <span className="text-xs text-text-primary">
            {t('knowledgeConfiguration.linkDataSource')}
          </span>
        </Button>
      </section>
      <section className="flex flex-col gap-2">
        {pipelineNode.map(
          (item) =>
            item.id && (
              <DataSourceItem
                key={item.id}
                itemRef={(el) => {
                  itemRefs.current[item.id] = el;
                }}
                openLinkModalFunc={openLinkModalFunc}
                unbindFunc={unbindFunc}
                handleAutoParse={handleAutoParse}
                {...item}
              />
            ),
        )}
      </section>
      <LinkDataSourceModal
        selectedList={data as IConnector[]}
        open={openLinkModal}
        setOpen={(open: boolean) => {
          openLinkModalFunc(open);
        }}
        onSubmit={handleLinkOrEditSubmit}
      />
    </div>
  );
};
export default LinkDataSource;
