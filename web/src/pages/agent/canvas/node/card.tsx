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

import { ModelTypeMap } from '@/components/model-tree-select';
import { ModelReferenceLabel } from '@/ee/components/model-reference-label';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import {
  useCompilationTemplateGroupOptions,
  useCompilationTemplateGroupValidIds,
} from '@/hooks/use-compilation-template-group-request';
import { useFetchBuiltinCompilationTemplates } from '@/hooks/use-compilation-template-request';
import {
  ModelResourceAccessUserIdContext,
  useModelValidIds,
} from '@/hooks/use-llm-request';
import { cn } from '@/lib/utils';
import { TriangleAlert } from 'lucide-react';
import { PropsWithChildren, useContext } from 'react';
import { useTranslation } from 'react-i18next';
import { useResourceTenantId } from '../../context';

export function CardWithForm() {
  return (
    <Card className="w-[350px]">
      <CardHeader>
        <CardTitle>Create project</CardTitle>
        <CardDescription>Deploy your new project in one-click.</CardDescription>
      </CardHeader>
      <CardContent>
        <form>
          <div className="grid w-full items-center gap-4">
            <div className="flex flex-col space-y-1.5">
              <Label htmlFor="name">Name</Label>
              <Input id="name" placeholder="Name of your project" />
            </div>
            <div className="flex flex-col space-y-1.5">
              <Label htmlFor="framework">Framework</Label>
              <Select>
                <SelectTrigger id="framework">
                  <SelectValue placeholder="Select" />
                </SelectTrigger>
                <SelectContent position="popper">
                  <SelectItem value="next">Next.js</SelectItem>
                  <SelectItem value="sveltekit">SvelteKit</SelectItem>
                  <SelectItem value="astro">Astro</SelectItem>
                  <SelectItem value="nuxt">Nuxt.js</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>
        </form>
      </CardContent>
      <CardFooter className="flex justify-between">
        <Button variant="outline">Cancel</Button>
        <Button>Deploy</Button>
      </CardFooter>
    </Card>
  );
}

type LabelCardProps = {
  className?: string;
} & PropsWithChildren &
  React.HTMLAttributes<HTMLElement>;

export function LabelCard({ children, className, ...props }: LabelCardProps) {
  return (
    <div
      className={cn(
        'bg-bg-card rounded-sm p-1 text-text-secondary text-xs',
        className,
      )}
      {...props}
    >
      {children}
    </div>
  );
}

export function LLMLabelCard({
  llmId,
  modelTypes = ModelTypeMap.llm_id,
}: {
  llmId?: string;
  modelTypes?: string[];
}) {
  const resourceTenantId = useResourceTenantId();
  const { t } = useTranslation();
  // Validity is checked against the canvas owner's models: a shared canvas
  // runs with the owner's models, while an imported dsl.json makes the
  // importer the owner — anything else is flagged. Gated on isFetched so a
  // slow list never flashes a false error state. The display name likewise
  // resolves through the owner's list.
  const { validIds, isFetched, getPendingMessage } = useModelValidIds(
    modelTypes,
    resourceTenantId,
  );

  const pendingMessage = llmId ? getPendingMessage?.(llmId) : undefined;
  const isUnavailable =
    !!llmId && !pendingMessage && isFetched && !validIds.has(llmId);
  // An empty model keeps the historical red state; a loading list shows nothing.
  const isInvalid = llmId ? isUnavailable : true;

  return (
    <LabelCard
      className={isInvalid ? 'bg-state-error-5 border-state-error border' : ''}
      title={
        pendingMessage ??
        (isUnavailable ? t('common.modelUnavailable') : undefined)
      }
    >
      <span className="flex items-center gap-1.5">
        {isUnavailable && (
          <TriangleAlert className="size-4 shrink-0 text-state-error" />
        )}
        <ModelReferenceLabel value={llmId} ownerTenantId={resourceTenantId} />
      </span>
    </LabelCard>
  );
}

export function CompilationTemplateLabelCard({
  groupId,
  templateId,
  builtinCompilerId,
}: {
  groupId?: string;
  /** Legacy single-template reference (a builtin template id or a user template). */
  templateId?: string;
  builtinCompilerId?: string;
}) {
  const { t } = useTranslation();
  const accessUserId = useContext(ModelResourceAccessUserIdContext);
  const { options } = useCompilationTemplateGroupOptions(accessUserId);
  const { data: builtins } = useFetchBuiltinCompilationTemplates();
  // Validity is checked against the canvas owner's groups: a shared canvas
  // runs with the owner's groups, while an imported dsl.json makes the
  // importer the owner — anything else is flagged. Gated on isFetched so a
  // slow list never flashes a false error state. Builtin compilers ship with
  // the product and a direct template reference is not group-checked, so
  // neither can be "unavailable" here.
  const { validIds, isFetched } =
    useCompilationTemplateGroupValidIds(accessUserId);

  const referencedId = builtinCompilerId || templateId;
  const builtin = referencedId
    ? builtins.find((template) => template.id === referencedId)
    : undefined;
  const groupName =
    builtin?.display_name ??
    builtin?.id ??
    (builtinCompilerId ? builtinCompilerId : undefined) ??
    templateId ??
    options.find((option) => option.value === groupId)?.label ??
    groupId;
  const isUnavailable =
    !!groupName &&
    !referencedId &&
    !!groupId &&
    isFetched &&
    !validIds.has(groupId);

  return (
    <LabelCard
      className={cn(
        'text-text-primary flex justify-between flex-col gap-1',
        isUnavailable && 'bg-state-error-5 border-state-error border',
      )}
      title={
        isUnavailable
          ? t('knowledgeConfiguration.compilationTemplateUnavailable')
          : undefined
      }
    >
      <span className="text-text-secondary">
        {t('knowledgeConfiguration.compilationTemplate')}
      </span>
      <span className="flex items-center gap-1.5">
        {isUnavailable && (
          <TriangleAlert className="size-4 shrink-0 text-state-error" />
        )}
        <span className="truncate">{groupName}</span>
      </span>
    </LabelCard>
  );
}
