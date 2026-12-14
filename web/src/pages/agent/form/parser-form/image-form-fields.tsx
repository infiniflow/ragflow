import { MissingModelLabel } from '@/components/llm-select/llm-label';
import {
  ModelTreeSelectFormField,
  ModelTypeMap,
  useModelTree,
} from '@/components/model-tree-select';
import { collapseInstanceModels } from '@/components/model-tree-utils';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { TreeSelect } from '@/components/tree-select';
import message from '@/components/ui/message';
import { Switch } from '@/components/ui/switch';
import { useCallback, useMemo } from 'react';
import { useFormContext, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { useResourceTenantId } from '../../context';
import { CommonProps } from './interface';
import { ParserFormSchemaType } from './schema';
import { buildFieldNameWithPrefix } from './utils';

type ImageOcrSwitchProps = {
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
};

// Stable references: useModelTree keys its memoized tree on their identity.
const ImageOcrModelTypes = ['ocr'];
// Only providers whose driver implements OCRFile for images are offered. The
// OCR model-type bit alone is not enough: most drivers return "no such method".
// Keep this list in sync with the backend image OCR driver allowlist.
const ImageOcrProviders = [
  'DeepDoc',
  'PaddleOCR',
  'PaddleOCR.local',
  'MiniCPM-OCR',
  'Mistral',
  'Mistral OCR',
  'SoMark',
  'Unlimited-OCR-2',
  '302.AI',
  'BaiduYiyan',
  'GiteeAI',
  'ZHIPU-AI',
  'XiaomiOCR',
];
const DeepDocProvider = 'DeepDoc';
const DeepDocBuiltIn = 'deepdoc';
const DeepDocInMemoryRef = 'deepdoc@default@infiniflow';

// OCR can only be turned off while the global vision enhancement is on: with
// neither, the image carries no text and the backend rejects the canvas.
function ImageOcrSwitch({ checked, onCheckedChange }: ImageOcrSwitchProps) {
  const { t } = useTranslation();
  const { control } = useFormContext<ParserFormSchemaType>();
  const visionEnabled = useWatch({
    control,
    name: 'enable_vision_enhancement',
  });

  const handleCheckedChange = useCallback(
    (next: boolean) => {
      if (!next && !visionEnabled) {
        message.warning(t('flow.imageTextSourceRequired'));
        return;
      }
      onCheckedChange(next);
    },
    [onCheckedChange, visionEnabled, t],
  );

  return <Switch checked={checked} onCheckedChange={handleCheckedChange} />;
}

/**
 * One provider -> instance tree replaces the engine radio. The selected node
 * still derives the stored parse_method engine token (deepdoc/paddleocr) and
 * writes the concrete instance or model reference into layout_recognizer,
 * exactly like the PDF parser selector.
 */
function ImageOcrModelFields({ prefix }: CommonProps) {
  const { t } = useTranslation();
  const resourceTenantId = useResourceTenantId();
  // Untyped context: field names are built dynamically via the family prefix,
  // which the generic FieldPath union cannot express.
  const form = useFormContext();
  const {
    treeData: modelTree,
    allAddedModels,
    models,
    isFetched,
    isError,
  } = useModelTree({
    modelTypes: ImageOcrModelTypes,
    providers: ImageOcrProviders,
    resourceTenantId,
  });
  const ocrModels = useMemo(
    () => models.filter((model) => model.model_id),
    [models],
  );
  const treeData = useMemo(() => {
    const collapsed = collapseInstanceModels(modelTree, ImageOcrProviders);
    // Keep a working local engine selectable even when the model request
    // fails or the cache is empty. Dedupe against a synthesized DeepDoc node.
    const containsDeepDoc = (nodes: typeof collapsed): boolean =>
      nodes.some(
        (node) =>
          node.id === DeepDocBuiltIn ||
          node.id === DeepDocInMemoryRef ||
          (node.children?.length ? containsDeepDoc(node.children) : false),
      );
    const hasDeepDocNode = containsDeepDoc(collapsed);
    const withDeepDoc = hasDeepDocNode
      ? collapsed
      : [
          {
            id: DeepDocBuiltIn,
            title: t('flow.imageOcrBuiltInEngine'),
            children: [],
          },
          ...collapsed,
        ];
    // Stored deployments may carry "Mistral OCR" as the provider name. Show
    // the standard name while keeping the node id (and collapse behaviour).
    return withDeepDoc.map((node) =>
      node.id === 'Mistral OCR'
        ? {
            ...node,
            title: 'Mistral',
            searchKeywords: [...(node.searchKeywords ?? []), 'Mistral OCR'],
          }
        : node,
    );
  }, [modelTree, t]);
  const renderMissingModel = useCallback(
    (value: string) => (
      <MissingModelLabel value={value} resourceTenantId={resourceTenantId} />
    ),
    [resourceTenantId],
  );

  const parseMethodField = buildFieldNameWithPrefix('parse_method', prefix);
  const layoutField = buildFieldNameWithPrefix('layout_recognizer', prefix);
  const engine = form.watch(parseMethodField) as string | undefined;
  const selectedRef = (form.watch(layoutField) as string | undefined) ?? '';
  const isDeepDocEngine =
    typeof engine === 'string' && engine.toLowerCase() === 'deepdoc';

  // A tree node carries a model_id; a DeepDoc setup persists an instance_id.
  // Map back to the node id so the stored value renders as a selected option.
  const normalizedValue = useMemo(() => {
    const ref = selectedRef.trim();
    if (!isDeepDocEngine) return selectedRef;
    if (ref === DeepDocBuiltIn || ref === DeepDocInMemoryRef) {
      const builtIn = allAddedModels.find(
        (model) => model.model_id === ref,
      )?.model_id;
      return (
        builtIn ??
        allAddedModels.find((model) => model.model_id === DeepDocInMemoryRef)
          ?.model_id ??
        DeepDocBuiltIn
      );
    }
    if (ref) {
      const byInstance = allAddedModels.find(
        (model) =>
          model.provider_name === DeepDocProvider && model.instance_id === ref,
      );
      return byInstance?.model_id ?? ref;
    }
    return (
      allAddedModels.find((model) => model.model_id === DeepDocBuiltIn)
        ?.model_id ??
      allAddedModels.find((model) => model.model_id === DeepDocInMemoryRef)
        ?.model_id ??
      allAddedModels.find(
        (model) => model.provider_name === DeepDocProvider && model.model_id,
      )?.model_id ??
      DeepDocBuiltIn
    );
  }, [isDeepDocEngine, selectedRef, allAddedModels]);

  const handleChange = useCallback(
    (value: string) => {
      const nodeID = value.trim();
      if (!nodeID) {
        form.setValue(parseMethodField, 'deepdoc', {
          shouldDirty: true,
          shouldValidate: true,
        });
        form.setValue(layoutField, '', {
          shouldDirty: true,
          shouldValidate: true,
        });
        return;
      }
      const selected = allAddedModels.find(
        (model) => model.model_id === nodeID,
      );
      const isDeepDoc =
        selected?.provider_name?.toLowerCase() ===
          DeepDocProvider.toLowerCase() ||
        nodeID === DeepDocBuiltIn ||
        nodeID === DeepDocInMemoryRef;
      if (isDeepDoc) {
        const instanceID =
          nodeID === DeepDocBuiltIn
            ? ''
            : nodeID === DeepDocInMemoryRef
              ? nodeID
              : selected?.instance_id || nodeID;
        form.setValue(parseMethodField, 'deepdoc', {
          shouldDirty: true,
          shouldValidate: true,
        });
        form.setValue(layoutField, instanceID, {
          shouldDirty: true,
          shouldValidate: true,
        });
        return;
      }
      form.setValue(parseMethodField, 'paddleocr', {
        shouldDirty: true,
        shouldValidate: true,
      });
      form.setValue(layoutField, nodeID, {
        shouldDirty: true,
        shouldValidate: true,
      });
    },
    [allAddedModels, form, layoutField, parseMethodField],
  );

  const description = isError ? (
    <span role="alert" className="text-state-error">
      {t('flow.imageOcrModelsError')}
    </span>
  ) : isFetched && ocrModels.length === 0 ? (
    <span role="status">{t('flow.imageOcrNoModels')}</span>
  ) : undefined;

  return (
    <>
      {/* parse_method is a derived storage token, not a user input. Register
          it so it stays in the submitted values; the visible field owns the
          model reference and its validation message. */}
      <input type="hidden" {...form.register(parseMethodField)} />
      <RAGFlowFormItem
        name={layoutField}
        label={t('flow.imageOcrParsingMethod')}
        tooltip={t('flow.imageOcrParsingMethodTip')}
        description={description}
      >
        {() => (
          <TreeSelect
            keyboardNavigable
            data={treeData}
            value={normalizedValue}
            onChange={handleChange}
            placeholder={t('flow.imageOcrModelPlaceholder')}
            loading={!isFetched}
            renderMissingValue={renderMissingModel}
            renderSelected={(node) =>
              node
                ? (node.label ?? node.title)
                : t('flow.imageOcrModelPlaceholder')
            }
            showSearch
            defaultExpandAll
            testId="image-ocr-model"
          />
        )}
      </RAGFlowFormItem>
    </>
  );
}

/** Keeps optional OCR selection separate from the global VLM enhancement. */
export function ImageFormFields({ prefix }: CommonProps) {
  const { t } = useTranslation();
  const resourceTenantId = useResourceTenantId();
  const ocrEnabled = useWatch({
    name: buildFieldNameWithPrefix('ocr_enabled', prefix),
  });

  return (
    <>
      <RAGFlowFormItem
        name={buildFieldNameWithPrefix('ocr_enabled', prefix)}
        label={t('flow.imageOcr')}
        tooltip={t('flow.imageOcrTip')}
        horizontal={true}
        labelClassName="w-full"
        valueClassName="w-8"
      >
        {(field) => (
          <ImageOcrSwitch
            checked={!!field.value}
            onCheckedChange={field.onChange}
          />
        )}
      </RAGFlowFormItem>
      {ocrEnabled && <ImageOcrModelFields prefix={prefix} />}
      {ocrEnabled === false && (
        <ModelTreeSelectFormField
          name={buildFieldNameWithPrefix('image_vision_model_id', prefix)}
          label={t('flow.imageVisionModel')}
          tooltip={t('flow.imageVisionModelTip')}
          modelTypes={ModelTypeMap.img2txt_id}
          allowClear
          resourceTenantId={resourceTenantId}
        />
      )}
    </>
  );
}
