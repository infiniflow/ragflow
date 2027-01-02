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
import SvgIcon from '@/components/svg-icon';
import queritLogo from '@/assets/querit.png';
import search1apiLogo from '@/assets/search1api.png';
import scrapedoLogo from '@/assets/scrapedo.png';
import markdownIcon from '@/assets/svg/file-icon/md.svg';
import searchapiLogo from '@/assets/searchapi.png';
import serpwizLogo from '@/assets/svg/serpwiz.svg';
import exaLogo from '@/assets/exa.png';
import automatioLogo from '@/assets/svg/automatio.svg';
import gainflowLogo from '@/assets/svg/gainflow.svg';
import battleTrainingLogo from '@/assets/svg/battle-training.svg';
import octenLogo from '@/assets/svg/octen.svg';
import specstreamLogo from '@/assets/svg/specstream.svg';
import onecliLogo from '@/assets/svg/onecli.svg';
import tinyfishLogo from '@/assets/svg/tinyfish.svg';
import anySearchLogo from '@/assets/anysearch.webp';
import { EnterpriseOperatorIconMap } from '@/ee/components/operator-icon';
import { cn } from '@/lib/utils';
import {
  Columns3Cog,
  FileCode,
  FileText,
  HousePlus,
  Infinity as InfinityIcon,
  LogOut,
  LucideBlocks,
  LucideFile,
  LucideFilePlay,
  LucideFileStack,
  LucideHeading,
  LucideListPlus,
} from 'lucide-react';
import { Component } from 'react';
import { Operator } from '../constants/agent';

interface IProps {
  name: Operator;
  className?: string;
}

export const OperatorIconMap = {
  [Operator.Retrieval]: 'KR',
  [Operator.Begin]: 'house-plus',
  [Operator.Categorize]: 'a-QuestionClassification',
  [Operator.Message]: 'reply',
  [Operator.MemoryMessage]: 'reply',
  [Operator.Iteration]: 'loop',
  [Operator.Switch]: 'condition',
  [Operator.Code]: 'code-set',
  [Operator.Agent]: 'agent-ai',
  [Operator.UserFillUp]: 'await',
  [Operator.StringTransform]: 'a-textprocessing',
  [Operator.Note]: 'notebook-pen',
  [Operator.ExeSQL]: 'executesql-0',
  [Operator.Invoke]: 'httprequest-0',
  [Operator.Email]: 'sendemail-0',
  [Operator.ListOperations]: 'a-listoperations',
  [Operator.VariableAssigner]: 'a-ariableassigner',
  [Operator.VariableAggregator]: 'aggregator',
};

export const SVGIconMap = {
  [Operator.ArXiv]: 'arxiv',
  [Operator.GitHub]: 'github',
  [Operator.Bing]: 'bing',
  [Operator.DuckDuckGo]: 'duck',
  [Operator.Google]: 'google',
  [Operator.GoogleScholar]: 'google-scholar',
  [Operator.PubMed]: 'pubmed',
  [Operator.BGPT]: 'bgpt',
  [Operator.SearXNG]: 'searxng',
  [Operator.KeenableSearch]: 'keenable',
  [Operator.YouComSearch]: 'youcom',
  [Operator.PerplexitySearch]: 'perplexity',
  [Operator.SofyaSearch]: 'sofya',
  [Operator.TavilyExtract]: 'tavily',
  [Operator.TavilySearch]: 'tavily',
  [Operator.QueritContents]: 'querit',
  [Operator.QueritSearch]: 'querit',
  [Operator.Search1APISearch]: 'search1api',
  [Operator.Search1APICrawl]: 'search1api',
  [Operator.SearchApiSearch]: 'searchapi',
  [Operator.SerpWizSearch]: 'serpwiz',
  [Operator.TinyFishSearch]: 'tinyfish',
  [Operator.OctenSearch]: 'octen',
  [Operator.ExaSearch]: 'exa',
  [Operator.AutomatioSearch]: 'automatio',
  [Operator.GainflowSearch]: 'gainflow',
  [Operator.BattleTraining]: 'battle-training',
  [Operator.SpecStreamSearch]: 'specstream',
  [Operator.SpecStreamExtract]: 'specstream',
  [Operator.ScrapeDoExtract]: 'scrapedo',
  [Operator.ContextDevExtract]: 'file-icon/md',
  [Operator.AnySearchSearch]: 'anysearch',
  [Operator.AnySearchDiscover]: 'anysearch',
  [Operator.OneCLIRequest]: 'onecli',
  [Operator.AnySearchExtract]: 'anysearch',
  [Operator.Datacircle]: 'datacircle',
  [Operator.Wikipedia]: 'wikipedia',
  [Operator.YahooFinance]: 'yahoo-finance',
  [Operator.WenCai]: 'wencai',
  [Operator.Crawler]: 'crawler',
};
export const LucideIconMap = {
  [Operator.DataOperations]: FileCode,
  [Operator.Loop]: InfinityIcon,
  [Operator.ExitLoop]: LogOut,
  [Operator.DocGenerator]: FileText,
  [Operator.Compiler]: Columns3Cog,
  [Operator.File]: LucideFile,
  [Operator.Parser]: LucideFilePlay,
  [Operator.Tokenizer]: LucideListPlus,
  [Operator.GeneralChunker]: LucideBlocks,
  [Operator.TokenChunker]: LucideBlocks,
  [Operator.TitleChunker]: LucideHeading,
  [Operator.Extractor]: LucideFileStack,
};

export const LogoIconMap: Partial<Record<Operator, string>> = {
  [Operator.QueritContents]: queritLogo,
  [Operator.QueritSearch]: queritLogo,
  [Operator.Search1APISearch]: search1apiLogo,
  [Operator.Search1APICrawl]: search1apiLogo,
  [Operator.SearchApiSearch]: searchapiLogo,
  [Operator.SerpWizSearch]: serpwizLogo,
  [Operator.ExaSearch]: exaLogo,
  [Operator.AutomatioSearch]: automatioLogo,
  [Operator.BattleTraining]: battleTrainingLogo,
  [Operator.GainflowSearch]: gainflowLogo,
  [Operator.OctenSearch]: octenLogo,
  [Operator.TinyFishSearch]: tinyfishLogo,
  [Operator.SpecStreamSearch]: specstreamLogo,
  [Operator.SpecStreamExtract]: specstreamLogo,
  [Operator.ScrapeDoExtract]: scrapedoLogo,
  [Operator.ContextDevExtract]: markdownIcon,
  [Operator.AnySearchSearch]: anySearchLogo,
  [Operator.AnySearchDiscover]: anySearchLogo,
  [Operator.AnySearchExtract]: anySearchLogo,
  [Operator.OneCLIRequest]: onecliLogo,
};

// Logos too dark for the dark theme get a light tile there.
const LogoClassMap: Partial<Record<Operator, string>> = {
  [Operator.ScrapeDoExtract]: 'dark:rounded-sm dark:bg-text-primary',
};

function ScoredSwitchMark({ className }: { className?: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      className={cn('size-5', className)}
      aria-hidden="true"
    >
      <circle cx="12" cy="12" r="10" fill="currentColor" />
      <path
        d="M7 12.2 10.3 15.6 17 8.4"
        fill="none"
        stroke="var(--bg-base, #fff)"
        strokeWidth="2.6"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

const Empty = () => {
  return <div className="hidden"></div>;
};

class SvgErrorBoundary extends Component<{
  children: React.ReactNode;
  fallback?: React.ReactNode;
}> {
  state = { hasError: false };

  static getDerivedStateFromError() {
    return { hasError: true };
  }

  render() {
    if (this.state.hasError) {
      return this.props.fallback || <Empty />;
    }

    return this.props.children;
  }
}

const OperatorIcon = ({ name, className }: IProps) => {
  const Icon = OperatorIconMap[name as keyof typeof OperatorIconMap];
  const svgIcon = SVGIconMap[name as keyof typeof SVGIconMap];
  const LucideIcon =
    LucideIconMap[name as keyof typeof LucideIconMap] ??
    EnterpriseOperatorIconMap[name];

  const logo = LogoIconMap[name];
  if (logo) {
    return (
      <img
        src={logo}
        alt=""
        className={cn('size-5 object-contain', LogoClassMap[name], className)}
      />
    );
  }

  if (name === Operator.ScoredSwitch) {
    return <ScoredSwitchMark className={className} />;
  }

  if (name === Operator.Begin) {
    return (
      <div
        className={cn(
          'inline-block p-1 bg-accent-primary rounded-sm',
          className,
        )}
      >
        <HousePlus className="rounded size-3" />
      </div>
    );
  }

  if (Icon) {
    return (
      <SvgErrorBoundary fallback={<Empty />}>
        <IconFontFill
          name={Icon}
          className={cn('size-5 ', className)}
        ></IconFontFill>
      </SvgErrorBoundary>
    );
  }

  if (LucideIcon) {
    return (
      <SvgErrorBoundary fallback={<Empty />}>
        <LucideIcon className={cn('size-5', className)} />
      </SvgErrorBoundary>
    );
  }

  if (svgIcon) {
    return (
      <SvgErrorBoundary fallback={<Empty />}>
        <SvgIcon
          name={svgIcon}
          width={'100%'}
          className={cn('size-5 fill-current', className)}
        ></SvgIcon>
      </SvgErrorBoundary>
    );
  }

  return <Empty></Empty>;
};

export default OperatorIcon;
