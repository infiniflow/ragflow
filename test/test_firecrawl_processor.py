#
#  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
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

from pathlib import Path

import pytest


@pytest.mark.parametrize("length", [1600, 1700, 1800])
def test_firecrawl_stops_at_the_last_chunk(monkeypatch, length):
    monkeypatch.syspath_prepend(Path(__file__).resolve().parents[1] / "tools" / "firecrawl")
    from firecrawl_connector import ScrapedContent
    from firecrawl_processor import FirecrawlProcessor

    processor = FirecrawlProcessor()
    text = "A" * 800 + "B" * 200 + "C" * (length - 1000)
    document = processor.process_content(ScrapedContent(url="https://example.org/guide", markdown=text))
    chunks = processor.chunk_content(document)

    assert [chunk["content"] for chunk in chunks] == [text[:1000], text[800:]]
    assert [(chunk["metadata"]["chunk_start"], chunk["metadata"]["chunk_end"]) for chunk in chunks] == [(0, 1000), (800, length)]
    assert all(chunk["metadata"]["total_chunks"] == 2 for chunk in chunks)
