#
#  Copyright 2024 The InfiniFlow Authors. All Rights Reserved.
#
#  Licensed under the Apache License, Version 2.0 (the "License");
#  you may not use this file except in compliance with the License.
#  You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#
#  Unless required by applicable law or agreed to in writing, software
#  distributed under the License is distributed on an "AS IS" BASIS,
#  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
#  See the License for the specific language governing permissions and
#  limitations under the License.
#

import json
import logging
import math
import os
import re
import unicodedata

import numpy as np

from common.file_utils import get_project_base_directory
from rag.nlp import rag_tokenizer


MERGE_BREAK = "\x00"
"""Sentinel appended by `Dealer.pretoken` where a stop word (or stripped digit)
was removed. `Dealer.token_merge` never merges tokens across it, mirroring the
index side where stop words stay in the token stream. Never leaks into the
return value of either method."""


def _alphabetic_oov_frequency(term):
    """Estimate frequency for a Latin, Greek, or Cyrillic OOV term."""
    letter_count = 0
    for char in term:
        if char.isascii():
            if char.isalpha():
                letter_count += 1
            elif char not in " .-":
                return None
            continue
        script_name = unicodedata.name(char, "").split(" ", 1)[0]
        if char.isalpha() and script_name in {"LATIN", "GREEK", "CYRILLIC"}:
            letter_count += 1
        elif char not in " .-":
            return None
    if not letter_count:
        return None

    # Preserve the old frequency (300) for short words, then halve it every
    # two letters. This is a bounded, language-neutral prior: longer unknown
    # words are usually more informative, without outranking known terms by an
    # unbounded amount.
    exponent = max(0, letter_count - 3) / 2
    return max(10, round(300 / (2**exponent)))


class Dealer:
    def __init__(self):
        self.stop_words = set(
            [
                "请问",
                "您",
                "你",
                "我",
                "他",
                "是",
                "的",
                "就",
                "有",
                "于",
                "及",
                "即",
                "在",
                "为",
                "最",
                "有",
                "从",
                "以",
                "了",
                "将",
                "与",
                "吗",
                "吧",
                "中",
                "#",
                "什么",
                "怎么",
                "哪个",
                "哪些",
                "啥",
                "相关",
            ]
        )

        def load_dict(fnm):
            res = {}
            with open(fnm, "r", encoding="utf-8") as f:
                while True:
                    line = f.readline()
                    if not line:
                        break
                    arr = line.replace("\n", "").split("\t")
                    if len(arr) < 2:
                        res[arr[0]] = 0
                    else:
                        res[arr[0]] = int(arr[1])

            c = 0
            for _, v in res.items():
                c += v
            if c == 0:
                return set(res.keys())
            return res

        fnm = os.path.join(get_project_base_directory(), "rag/res")
        self.ne, self.df = {}, {}
        try:
            with open(os.path.join(fnm, "ner.json"), "r", encoding="utf-8") as f:
                self.ne = json.load(f)
        except Exception:
            logging.warning("Load ner.json FAIL!")
        freq_path = os.path.join(fnm, "term.freq")
        try:
            self.df = load_dict(freq_path)
        except FileNotFoundError:
            pass
        except (OSError, ValueError):
            logging.warning("Load term.freq FAIL!", exc_info=True)

    def pretoken(self, txt, num=False, stpwd=True):
        patt = [r"[~—\t @#%!<>,\.\?\":;'\{\}\[\]_=\(\)\|，。？》•●○↓《；‘’：“”【¥ 】…￥！、·（）×`&\\/「」\\]"]
        rewt = []
        for p, r in rewt:
            txt = re.sub(p, r, txt)

        res = []
        for t in rag_tokenizer.tokenize(txt).split():
            tk = t
            if (stpwd and tk in self.stop_words) or (re.match(r"[0-9]$", tk) and not num):
                res.append(MERGE_BREAK)
                continue
            for p in patt:
                if re.match(p, t):
                    tk = "#"
                    break
            # tk = re.sub(r"([\+\\-])", r"\\\1", tk)
            if tk != "#" and tk:
                res.append(tk)
        return res

    def token_merge(self, tks):
        def one_term(t):
            return len(t) == 1 or re.match(r"[0-9a-z]{1,2}$", t)

        def merge_segment(seg):
            res, i = [], 0
            while i < len(seg):
                j = i
                if i == 0 and one_term(seg[i]) and len(seg) > 1 and (len(seg[i + 1]) > 1 and not re.match(r"[0-9a-zA-Z]", seg[i + 1])):  # 多 工位
                    res.append(" ".join(seg[0:2]))
                    i = 2
                    continue

                while j < len(seg) and seg[j] and seg[j] not in self.stop_words and one_term(seg[j]):
                    j += 1
                if j - i > 1:
                    if j - i < 5:
                        res.append(" ".join(seg[i:j]))
                        i = j
                    else:
                        res.append(" ".join(seg[i : i + 2]))
                        i = i + 2
                else:
                    if len(seg[i]) > 0:
                        res.append(seg[i])
                    i += 1
            return res

        out, seg = [], []
        for t in tks:
            if t == MERGE_BREAK:
                if seg:
                    out.extend(merge_segment(seg))
                    seg = []
            else:
                seg.append(t)
        if seg:
            out.extend(merge_segment(seg))
        return [t for t in out if t]

    def ner(self, t):
        if not self.ne:
            return ""
        res = self.ne.get(t, "")
        if res:
            return res

    def split(self, txt):
        tks = []
        for t in re.sub(r"[ \t]+", " ", txt).split():
            if tks and re.match(r".*[a-zA-Z]$", tks[-1]) and re.match(r".*[a-zA-Z]$", t) and tks and self.ne.get(t, "") != "func" and self.ne.get(tks[-1], "") != "func":
                tks[-1] = tks[-1] + " " + t
            else:
                tks.append(t)
        return tks

    def weights(self, tks, preprocess=True):
        num_pattern = re.compile(r"[0-9,.]{2,}$")
        short_letter_pattern = re.compile(r"[a-z]{1,2}$")
        num_space_pattern = re.compile(r"[0-9. -]{2,}$")

        def ner(t):
            if num_pattern.match(t):
                return 2
            if short_letter_pattern.match(t):
                return 0.01
            if not self.ne or t not in self.ne:
                return 1
            m = {"toxic": 2, "func": 1, "corp": 3, "loca": 3, "sch": 3, "stock": 3, "firstnm": 1}
            return m[self.ne[t]]

        def postag(t):
            t = rag_tokenizer.tag(t)
            if t in set(["r", "c", "d"]):
                return 0.3
            if t in set(["ns", "nt"]):
                return 3
            if t in set(["n"]):
                return 2
            if re.match(r"[0-9-]+", t):
                return 2
            return 1

        def freq(t):
            if num_space_pattern.match(t):
                return 3
            s = rag_tokenizer.freq(t)
            if not s:
                oov_frequency = _alphabetic_oov_frequency(t)
                if oov_frequency is not None:
                    return oov_frequency
            if not s:
                s = 0

            if not s and len(t) >= 4:
                s = [tt for tt in rag_tokenizer.fine_grained_tokenize(t).split() if len(tt) > 1]
                if len(s) > 1:
                    s = np.min([freq(tt) for tt in s]) / 6.0
                else:
                    s = 0

            return max(s, 10)

        def df(t):
            if num_space_pattern.match(t):
                return 5
            if t in self.df:
                return self.df[t] + 3
            oov_frequency = _alphabetic_oov_frequency(t)
            if oov_frequency is not None:
                return oov_frequency
            if len(t) >= 4:
                s = [tt for tt in rag_tokenizer.fine_grained_tokenize(t).split() if len(tt) > 1]
                if len(s) > 1:
                    return max(3, np.min([df(tt) for tt in s]) / 6.0)

            return 3

        def idf(s, N):
            return math.log10(10 + ((N - s + 0.5) / (s + 0.5)))

        tw = []
        if not preprocess:
            idf1 = np.array([idf(freq(t), 10000000) for t in tks])
            idf2 = np.array([idf(df(t), 1000000000) for t in tks])
            wts = (0.3 * idf1 + 0.7 * idf2) * np.array([ner(t) * postag(t) for t in tks])
            wts = [s for s in wts]
            tw = list(zip(tks, wts))
        else:
            for tk in tks:
                tt = self.token_merge(self.pretoken(tk, True))
                idf1 = np.array([idf(freq(t), 10000000) for t in tt])
                idf2 = np.array([idf(df(t), 1000000000) for t in tt])
                wts = (0.3 * idf1 + 0.7 * idf2) * np.array([ner(t) * postag(t) for t in tt])
                wts = [s for s in wts]
                tw.extend(zip(tt, wts))

        S = np.sum([s for _, s in tw])
        return [(t, s / S) for t, s in tw]
