#
#  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
#
#  Licensed under the Apache License, Version 2.0 (the "License");
#  you may not use this file except in compliance with the License.
#  You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#

"""Behavioural coverage for the Bedrock credential guards.

Each driver raises a named error before it reaches boto3 when the key is
missing the fields its auth mode needs, and names the role and region when
AssumeRole itself fails. ``boto3.client`` is patched, so no AWS call is made.
"""

import json
from unittest.mock import MagicMock, patch

import pytest

from rag.llm.cv_model import BedrockCV
from rag.llm.embedding_model import BedrockEmbed
from rag.llm.rerank_model import BedrockRerank

MODEL = "amazon.rerank-v1:0"
EMBED_MODEL = "amazon.titan-embed-text-v2:0"
CV_MODEL = "amazon.nova-lite-v1:0"


def _key(**overrides):
    key = {"auth_mode": "access_key_secret", "bedrock_region": "eu-central-1", "bedrock_ak": "AKIA_TEST", "bedrock_sk": "secret_test"}
    key.update(overrides)
    return json.dumps(key)


def test_access_key_secret_requires_both_halves():
    for key in (_key(bedrock_ak=""), _key(bedrock_sk=""), _key(bedrock_ak=None)):
        with patch("boto3.client") as client_factory:
            with pytest.raises(ValueError, match="requires both bedrock_ak and bedrock_sk"):
                BedrockRerank(key, MODEL)
            client_factory.assert_not_called()


def test_iam_role_requires_a_role_arn():
    with patch("boto3.client") as client_factory:
        with pytest.raises(ValueError, match="requires aws_role_arn"):
            BedrockRerank(_key(auth_mode="iam_role", aws_role_arn=""), MODEL)
        client_factory.assert_not_called()


def test_iam_role_names_the_role_and_region_when_assume_role_fails():
    with patch("boto3.client") as client_factory:
        sts = MagicMock()
        sts.assume_role.side_effect = RuntimeError("AccessDenied")
        client_factory.return_value = sts
        with pytest.raises(RuntimeError) as err:
            BedrockRerank(_key(auth_mode="iam_role", aws_role_arn="arn:aws:iam::1:role/r"), MODEL)
    assert "arn:aws:iam::1:role/r" in str(err.value)
    assert "eu-central-1" in str(err.value)
    assert "AccessDenied" in str(err.value)


def test_iam_role_rejects_an_empty_credentials_response():
    with patch("boto3.client") as client_factory:
        sts = MagicMock()
        sts.assume_role.return_value = {}
        client_factory.return_value = sts
        with pytest.raises(RuntimeError, match="returned no Credentials"):
            BedrockRerank(_key(auth_mode="iam_role", aws_role_arn="arn:aws:iam::1:role/r"), MODEL)


def test_embed_access_key_secret_requires_both_halves():
    for key in (_key(bedrock_ak=""), _key(bedrock_sk=""), _key(bedrock_ak=None)):
        with patch("boto3.client") as client_factory:
            with pytest.raises(ValueError, match="requires both bedrock_ak and bedrock_sk"):
                BedrockEmbed(key, EMBED_MODEL)
            client_factory.assert_not_called()


def test_embed_iam_role_requires_a_role_arn():
    with patch("boto3.client") as client_factory:
        with pytest.raises(ValueError, match="requires aws_role_arn"):
            BedrockEmbed(_key(auth_mode="iam_role", aws_role_arn=""), EMBED_MODEL)
        client_factory.assert_not_called()


def test_embed_iam_role_names_the_role_and_region_when_assume_role_fails():
    with patch("boto3.client") as client_factory:
        sts = MagicMock()
        sts.assume_role.side_effect = RuntimeError("AccessDenied")
        client_factory.return_value = sts
        with pytest.raises(RuntimeError) as err:
            BedrockEmbed(_key(auth_mode="iam_role", aws_role_arn="arn:aws:iam::1:role/r"), EMBED_MODEL)
    assert "arn:aws:iam::1:role/r" in str(err.value)
    assert "eu-central-1" in str(err.value)
    assert "AccessDenied" in str(err.value)


def test_embed_iam_role_uses_the_configured_region_for_sts_and_runtime():
    """Both the STS call and the runtime client take the region from the key."""
    runtime = MagicMock()
    sts = MagicMock()
    sts.assume_role.return_value = {"Credentials": {"AccessKeyId": "ASIA_TEST", "SecretAccessKey": "s", "SessionToken": "t"}}

    def _client(*args, **kwargs):
        service = kwargs.get("service_name") or (args[0] if args else None)
        return sts if service == "sts" else runtime

    with patch("boto3.client", side_effect=_client) as client_factory:
        BedrockEmbed(_key(auth_mode="iam_role", aws_role_arn="arn:aws:iam::1:role/r"), EMBED_MODEL)

    regions = [call.kwargs.get("region_name") for call in client_factory.call_args_list]
    assert regions == ["eu-central-1", "eu-central-1"]
    assert client_factory.call_args_list[-1].kwargs["aws_access_key_id"] == "ASIA_TEST"


def test_cv_access_key_secret_requires_both_halves():
    for key in (_key(bedrock_ak=""), _key(bedrock_sk="")):
        cv = BedrockCV(key, CV_MODEL)
        with pytest.raises(ValueError, match="requires both bedrock_ak and bedrock_sk"):
            cv._get_aws_creds()


def test_cv_iam_role_requires_a_role_arn():
    cv = BedrockCV(_key(auth_mode="iam_role", aws_role_arn=""), CV_MODEL)
    with pytest.raises(ValueError, match="requires aws_role_arn"):
        cv._get_aws_creds()


def test_cv_iam_role_names_the_role_and_region_when_assume_role_fails():
    cv = BedrockCV(_key(auth_mode="iam_role", aws_role_arn="arn:aws:iam::1:role/r"), CV_MODEL)
    with patch("boto3.client") as client_factory:
        sts = MagicMock()
        sts.assume_role.side_effect = RuntimeError("AccessDenied")
        client_factory.return_value = sts
        with pytest.raises(RuntimeError) as err:
            cv._get_aws_creds()
    assert "arn:aws:iam::1:role/r" in str(err.value)
    assert "eu-central-1" in str(err.value)
    assert "AccessDenied" in str(err.value)
