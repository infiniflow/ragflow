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

import { IconMap, LLMFactory } from '@/constants/llm';
import { cn } from '@/lib/utils';
import Icon from '@ant-design/icons';
import { IconComponentProps } from '@ant-design/icons/lib/components/Icon';
import { File as LucideFile } from 'lucide-react';
import { memo, useMemo } from 'react';
import { IconFontFill } from './icon-font';
import { RAGFlowAvatar } from './ragflow-avatar';
import { useIsDarkTheme } from './theme-provider';

const svgModules = import.meta.glob('@/assets/svg/**/*.svg', {
  eager: true,
  query: '?url',
});

const routeList: { name: string; value: string }[] = Object.entries(
  svgModules,
).map(([path, module]) => {
  const name = path.replace(/^.*\/assets\/svg\//, '').replace(/\.[^/.]+$/, '');
  // @ts-ignore
  return { name, value: module.default || module };
});

export const hasSvgIcon = (name: string) =>
  routeList.some((item) => item.name === name);

interface IProps extends IconComponentProps {
  name: string;
  width: string | number;
  height?: string | number;
  imgClass?: string;
}

const SvgIcon = memo(
  ({ name, width, height, imgClass, ...restProps }: IProps) => {
    const ListItem = routeList.find((item) => item.name === name);
    if (!ListItem) {
      // A missing file-type icon (e.g. a CAD .dwg/.dxf document) must not fall
      // through to an <img> without src, which the browser paints as a broken
      // image. Fall back to a generic document glyph, and render nothing for
      // any other unknown icon.
      return name.startsWith('file-icon/') ? (
        <LucideFile size={Number(width) || 16} className={imgClass} />
      ) : null;
    }
    return (
      <Icon
        component={() => (
          <img
            src={ListItem?.value}
            alt=""
            width={width}
            height={height}
            className={cn(imgClass, 'max-w-full')}
          />
        )}
        {...(restProps as any)}
      />
    );
  },
);

SvgIcon.displayName = 'SvgIcon';

const themeIcons = [
  LLMFactory.FishAudio,
  LLMFactory.TogetherAI,
  LLMFactory.Meituan,
  LLMFactory.Longcat,
  LLMFactory.MinerU,
  LLMFactory.MinerUNet,
  LLMFactory.JiekouAI,
  LLMFactory.Perplexity,
  LLMFactory.Sarvam,
  LLMFactory.Scaleway,
  LLMFactory.AMDTokenLab,
  LLMFactory.Wafer,
];

const svgIcons = [
  LLMFactory.LocalAI,
  LLMFactory.Lebrel,
  // LLMFactory.VolcEngine,
  // LLMFactory.MiniMax,
  LLMFactory.Gemini,
  LLMFactory.StepFun,
  LLMFactory.MinerU,
  LLMFactory.MinerUNet,
  LLMFactory.PaddleOCR,
  LLMFactory.PaddleOCRLocal,
  LLMFactory.MiniCPMOCR,
  LLMFactory.N1n,
  // LLMFactory.DeerAPI,
  LLMFactory.Avian,
  LLMFactory.RAGcon,
  LLMFactory.SoMark,
  LLMFactory.NewAPI,
  LLMFactory.DaoXE,
  LLMFactory.Astraflow,
  LLMFactory.AstraflowCN,
  LLMFactory.FuturMix,
  LLMFactory.Xiaomi,
  LLMFactory.XiaomiOCR,
  LLMFactory.YouDao,
  LLMFactory.BAAI,
  LLMFactory.NomicAI,
  LLMFactory.SentenceTransformers,
  LLMFactory.Grok,
  LLMFactory.FastEmbed,
  LLMFactory.HuaweiCloud,
  LLMFactory.OrcaRouter,
  LLMFactory.Qiniu,
  LLMFactory.TokenHub,
  LLMFactory.FunASR,
  LLMFactory.AIMLAPI,
  LLMFactory.GreenPT,
  LLMFactory.GutsVerse,
  LLMFactory.Synthorai,
  LLMFactory.ApiRoute,
  LLMFactory.MWS,
  LLMFactory.CheaperInference,
  LLMFactory.Opper,
  LLMFactory.TrustedRouter,
  LLMFactory.EmpirioLabs,
  LLMFactory.AIStupidLevel,
  LLMFactory.Runcrate,
  LLMFactory.Nace,
  LLMFactory.WorldRouter,
  LLMFactory.CloudGPU,
  LLMFactory.Obscurify,
  LLMFactory.HostingerRouter,
  LLMFactory.Cheapaimodel,
  LLMFactory.Wally,
  LLMFactory.Onomeo,
  LLMFactory.Shengsuanyun,
  LLMFactory.Synap,
  LLMFactory.Wiro,
  LLMFactory.Crusoe,
  LLMFactory.MartLLM,
  LLMFactory.HopBase,
  LLMFactory.GreenNode,
  LLMFactory.Morse,
  LLMFactory.Scaleway,
  LLMFactory.TeamoRouter,
  LLMFactory.Straitly,
  LLMFactory.Sarvam,
  LLMFactory.UncensoredLabs,
  LLMFactory.Lunomi,
  LLMFactory.RuAPI,
  LLMFactory.Vuto,
  LLMFactory.Infer,
  LLMFactory.AtmoRouter,
  LLMFactory.AMDTokenLab,
  LLMFactory.BF16,
  LLMFactory.Airub,
  LLMFactory.Flatkey,
  LLMFactory.BeatAPI,
  LLMFactory.Wafer,
];

export const LlmIcon = ({
  name,
  height = 48,
  width = 48,
  imgClass,
}: {
  name: string;
  height?: number;
  width?: number;
  imgClass?: string;
}) => {
  const isDark = useIsDarkTheme();
  const icon = useMemo(() => {
    const icontemp = IconMap[name as keyof typeof IconMap];
    if (themeIcons.includes(name as LLMFactory)) {
      if (isDark) {
        return icontemp + '-dark';
      } else {
        return icontemp + '-bright';
      }
    }
    return icontemp;
  }, [name, isDark]);

  if (svgIcons.includes(name as LLMFactory)) {
    return (
      <SvgIcon
        name={`llm/${icon}`}
        width={width}
        height={height}
        imgClass={imgClass}
      ></SvgIcon>
    );
  }

  return icon ? (
    <IconFontFill
      name={icon}
      className={cn('size-8 flex items-center justify-center', imgClass)}
    />
  ) : (
    <IconFontFill
      name={'moxing-default'}
      className={cn('size-8 flex items-center justify-center', imgClass)}
    />
  );
};

export const HomeIcon = ({
  name,
  height = '32',
  width = '32',
  imgClass,
}: {
  name: string;
  height?: string | number;
  width?: string | number;
  imgClass?: string;
}) => {
  const isDark = useIsDarkTheme();
  const icon = isDark ? name : `${name}-bri`;

  return icon ? (
    <SvgIcon
      name={`home-icon/${icon}`}
      width={width}
      height={height}
      imgClass={imgClass}
    ></SvgIcon>
  ) : (
    <RAGFlowAvatar avatar={'user'}></RAGFlowAvatar>
  );
};

export default SvgIcon;
