import pytest

from rag.nlp.term_weight import Dealer, MERGE_BREAK


@pytest.fixture(scope="module")
def dealer():
    return Dealer()


def test_pretoken_marks_removed_stopword_boundary(dealer, monkeypatch):
    import rag.nlp.rag_tokenizer as rag_tokenizer_mod

    monkeypatch.setattr(rag_tokenizer_mod, "tokenize", lambda txt: "谢 国 良 是 的")
    tokens = dealer.pretoken("谢国良是干的")
    assert MERGE_BREAK in tokens
    assert "是" not in tokens
    assert "的" not in tokens


def test_merge_never_spans_removed_stopword(dealer, monkeypatch):
    import rag.nlp.rag_tokenizer as rag_tokenizer_mod

    monkeypatch.setattr(rag_tokenizer_mod, "tokenize", lambda txt: "谢 国 良 是 干 的")
    merged = dealer.token_merge(dealer.pretoken("谢国良是干的"))
    assert "谢 国 良 干" not in merged
    assert "谢 国 良" in merged
    assert "干" in merged
    assert MERGE_BREAK not in merged


def test_merge_output_within_segment_unchanged(dealer):
    assert dealer.token_merge(["谢", "国", "良"]) == ["谢 国 良"]
    assert dealer.token_merge(["多", "工位"]) == ["多 工位"]


def test_pretoken_without_stpwd_no_sentinel(dealer, monkeypatch):
    import rag.nlp.rag_tokenizer as rag_tokenizer_mod

    monkeypatch.setattr(rag_tokenizer_mod, "tokenize", lambda txt: "谢 国 良 是 的")
    tokens = dealer.pretoken("谢国良是干的", stpwd=False)
    assert MERGE_BREAK not in tokens
