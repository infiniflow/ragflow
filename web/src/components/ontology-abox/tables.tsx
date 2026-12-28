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

import { TableEmpty } from '@/components/table-skeleton';
import { Button } from '@/components/ui/button';
import { RAGFlowPagination } from '@/components/ui/ragflow-pagination';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { AboxPageSize } from '@/hooks/use-ontology-abox-request';
import type {
  IStructureGraphEntity,
  IStructureGraphRelation,
} from '@/interfaces/database/document-structure';
import { cn } from '@/lib/utils';
import { type MouseEvent, type ReactNode, useCallback } from 'react';
import { useTranslation } from 'react-i18next';

import { classColor } from './adapters';

/** The class pill. Colour is the same hash the canvas uses, so a row and its
 * bubble read as the same class. */
export function ClassPill({ type }: { type?: string }) {
  const color = classColor(type);
  return (
    <span
      className="inline-flex h-5 max-w-[160px] items-center gap-1 rounded-full border px-2 text-[10px]"
      style={{
        borderColor: `${color}66`,
        backgroundColor: `${color}1f`,
      }}
    >
      <span
        className="inline-block size-1.5 shrink-0 rounded-full"
        style={{ backgroundColor: color }}
      />
      <span className="truncate">{type || '—'}</span>
    </span>
  );
}

function AboxPager({
  total,
  page,
  onPage,
}: {
  total: number;
  page: number;
  onPage: (next: number) => void;
}) {
  const handleChange = useCallback(
    (next: number) => {
      onPage(next);
    },
    [onPage],
  );
  return (
    <div className="flex flex-none items-center border-t border-border-button px-3 py-2">
      <RAGFlowPagination
        current={page}
        pageSize={AboxPageSize}
        total={total}
        onChange={handleChange}
        showSizeChanger={false}
      />
    </div>
  );
}

type AboxColumn = {
  key: string;
  label: string;
  align?: 'left' | 'right';
};

/**
 * The table frame shared by both row views: sticky header, scrolling body, the
 * empty row and the pagination bar. Only the columns and the body rows differ.
 */
function AboxTableFrame({
  columns,
  hasRows,
  page,
  total,
  onPage,
  children,
}: {
  columns: AboxColumn[];
  hasRows: boolean;
  page: number;
  total: number;
  onPage: (next: number) => void;
  children: ReactNode;
}) {
  return (
    <>
      <div className="min-h-0 flex-1 overflow-auto">
        <Table rootClassName="rounded-none" className="text-xs">
          <TableHeader>
            <TableRow className="text-[10px] uppercase tracking-wide text-text-secondary hover:bg-transparent">
              {columns.map((column) => (
                <TableHead
                  key={column.key}
                  className={cn(
                    'px-3 py-2 font-medium',
                    column.align === 'right' ? 'text-right' : 'text-left',
                  )}
                >
                  {column.label}
                </TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>
            {hasRows ? children : <TableEmpty columnsLength={columns.length} />}
          </TableBody>
        </Table>
      </div>
      {hasRows && <AboxPager total={total} page={page} onPage={onPage} />}
    </>
  );
}

function SourceDocsButton({
  count,
  onOpen,
}: {
  count: number;
  onOpen: () => void;
}) {
  const handleClick = useCallback(
    (event: MouseEvent) => {
      event.stopPropagation();
      onOpen();
    },
    [onOpen],
  );
  return (
    <Button
      type="button"
      variant="ghost"
      size="sm"
      className="h-5 px-1 text-xs text-text-accent"
      onClick={handleClick}
    >
      {count}
    </Button>
  );
}

function EntityRow({
  row,
  index,
  active,
  onSelect,
  onOpenEvidence,
}: {
  row: IStructureGraphEntity;
  index: number;
  active: boolean;
  onSelect: (row: IStructureGraphEntity, key: string) => void;
  onOpenEvidence: (row: IStructureGraphEntity) => void;
}) {
  const key = `${row.scope ?? ''}:${row.doc_id ?? ''}:${row.name ?? ''}:${index}`;
  const handleClick = useCallback(() => {
    onSelect(row, key);
  }, [key, onSelect, row]);
  const handleOpenEvidence = useCallback(() => {
    onOpenEvidence(row);
  }, [onOpenEvidence, row]);

  return (
    <TableRow
      onClick={handleClick}
      className={cn(
        'cursor-pointer border-b border-border-button/60 hover:bg-bg-base',
        active && 'bg-bg-base',
      )}
    >
      <TableCell className="max-w-[220px] truncate px-3 py-2 font-medium">
        {row.name || '—'}
      </TableCell>
      <TableCell className="px-3 py-2">
        <ClassPill type={row.type} />
      </TableCell>
      <TableCell className="max-w-[180px] truncate px-3 py-2 text-text-secondary">
        {row.aliases?.length ? row.aliases.join('、') : '—'}
      </TableCell>
      <TableCell className="max-w-[300px] truncate px-3 py-2 text-text-secondary">
        {row.description || row.discription || '—'}
      </TableCell>
      <TableCell className="px-3 py-2 text-right tabular-nums text-text-secondary">
        {Object.keys(row.attributes ?? {}).length}
      </TableCell>
      <TableCell className="px-3 py-2 text-right">
        <SourceDocsButton
          count={row.document_ids?.length ?? 0}
          onOpen={handleOpenEvidence}
        />
      </TableCell>
    </TableRow>
  );
}

function RelationRow({
  row,
  index,
  active,
  onSelect,
  onOpenEvidence,
}: {
  row: IStructureGraphRelation;
  index: number;
  active: boolean;
  onSelect: (row: IStructureGraphRelation, key: string) => void;
  onOpenEvidence: (row: IStructureGraphRelation) => void;
}) {
  const { t } = useTranslation();
  const key = `${row.doc_id ?? ''}:${row.from}:${row.type ?? ''}:${row.to}:${index}`;
  const handleClick = useCallback(() => {
    onSelect(row, key);
  }, [key, onSelect, row]);
  const handleOpenEvidence = useCallback(() => {
    onOpenEvidence(row);
  }, [onOpenEvidence, row]);

  return (
    <TableRow
      onClick={handleClick}
      className={cn(
        'cursor-pointer border-b border-border-button/60 hover:bg-bg-base',
        active && 'bg-bg-base',
      )}
    >
      <TableCell className="max-w-[200px] truncate px-3 py-2 font-medium">
        {row.from || '—'}
      </TableCell>
      <TableCell className="px-3 py-2 font-mono text-[11px] text-text-secondary">
        {row.type || '—'}
        {/* A reified relation is shorthand for an instance of this class;
            without the hint the extra attributes on that instance look
            unrelated to the edge. */}
        {row.via && (
          <div className="mt-0.5 text-[10px] text-text-disabled">
            {t('knowledgeCompilation.aboxRelationVia', {
              defaultValue: 'Reified by',
            })}
            {': '}
            {row.via}
          </div>
        )}
      </TableCell>
      <TableCell className="max-w-[200px] truncate px-3 py-2 font-medium">
        {row.to || '—'}
      </TableCell>
      <TableCell className="px-3 py-2">
        <div className="flex items-center gap-1">
          <ClassPill type={row.source_type} />
          <span className="text-text-secondary">→</span>
          <ClassPill type={row.target_type} />
        </div>
      </TableCell>
      <TableCell className="px-3 py-2 text-right">
        <SourceDocsButton
          count={row.document_ids?.length ?? 0}
          onOpen={handleOpenEvidence}
        />
      </TableCell>
    </TableRow>
  );
}

/** Rows of instances — the view that can reach the last row. */
export function EntityTable({
  rows,
  total,
  page,
  onPage,
  activeKey,
  onSelect,
  onOpenEvidence,
}: {
  rows: IStructureGraphEntity[];
  total: number;
  page: number;
  onPage: (next: number) => void;
  activeKey: string;
  onSelect: (row: IStructureGraphEntity, key: string) => void;
  onOpenEvidence: (row: IStructureGraphEntity) => void;
}) {
  const { t } = useTranslation();
  const columns: AboxColumn[] = [
    {
      key: 'entities',
      label: t('knowledgeCompilation.ontologyInstancesEntities', {
        defaultValue: 'Entities',
      }),
    },
    {
      key: 'class',
      label: t('knowledgeCompilation.ontologyTypeColumn', {
        defaultValue: 'Class',
      }),
    },
    {
      key: 'aliases',
      label: t('knowledgeCompilation.ontologyAliasColumn', {
        defaultValue: 'Aliases',
      }),
    },
    {
      key: 'description',
      label: t('knowledgeCompilation.ontologyDescriptionColumn', {
        defaultValue: 'Description',
      }),
    },
    {
      key: 'values',
      label: t('knowledgeCompilation.ontologyAttributeColumn', {
        defaultValue: 'Values',
      }),
      align: 'right',
    },
    {
      key: 'sources',
      label: t('knowledgeCompilation.aboxSourceDocs', {
        defaultValue: 'Sources',
      }),
      align: 'right',
    },
  ];

  return (
    <AboxTableFrame
      columns={columns}
      hasRows={rows.length > 0}
      page={page}
      total={total}
      onPage={onPage}
    >
      {rows.map((row, index) => {
        const key = `${row.scope ?? ''}:${row.doc_id ?? ''}:${row.name ?? ''}:${index}`;
        return (
          <EntityRow
            key={key}
            row={row}
            index={index}
            active={key === activeKey}
            onSelect={onSelect}
            onOpenEvidence={onOpenEvidence}
          />
        );
      })}
    </AboxTableFrame>
  );
}

/** Rows of assertions. */
export function RelationTable({
  rows,
  total,
  page,
  onPage,
  activeKey,
  onSelect,
  onOpenEvidence,
}: {
  rows: IStructureGraphRelation[];
  total: number;
  page: number;
  onPage: (next: number) => void;
  activeKey: string;
  onSelect: (row: IStructureGraphRelation, key: string) => void;
  onOpenEvidence: (row: IStructureGraphRelation) => void;
}) {
  const { t } = useTranslation();
  const columns: AboxColumn[] = [
    {
      key: 'from',
      label: t('knowledgeCompilation.ontologyFromColumn', {
        defaultValue: 'From',
      }),
    },
    {
      key: 'property',
      label: t('knowledgeCompilation.ontologyPropertyColumn', {
        defaultValue: 'Relation',
      }),
    },
    {
      key: 'to',
      label: t('knowledgeCompilation.ontologyToColumn', {
        defaultValue: 'To',
      }),
    },
    {
      key: 'endpoints',
      label: t('knowledgeCompilation.ontologyEndpointsColumn', {
        defaultValue: 'Endpoints',
      }),
    },
    {
      key: 'sources',
      label: t('knowledgeCompilation.aboxSourceDocs', {
        defaultValue: 'Sources',
      }),
      align: 'right',
    },
  ];

  return (
    <AboxTableFrame
      columns={columns}
      hasRows={rows.length > 0}
      page={page}
      total={total}
      onPage={onPage}
    >
      {rows.map((row, index) => {
        const key = `${row.doc_id ?? ''}:${row.from}:${row.type ?? ''}:${row.to}:${index}`;
        return (
          <RelationRow
            key={key}
            row={row}
            index={index}
            active={key === activeKey}
            onSelect={onSelect}
            onOpenEvidence={onOpenEvidence}
          />
        );
      })}
    </AboxTableFrame>
  );
}
