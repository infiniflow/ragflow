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

/**
 * Enterprise seam for the billing plan requests. The enterprise build replaces
 * this file with the price catalogue requests; open source has no billing, so
 * the current plan is empty.
 */

export const useFetchCurrentPlan = () => ({
  data: { plan_name: '' },
  loading: false,
});

export const useFetchPlanList = () => ({
  data: [],
  loading: false,
});

export const useCharge = () => ({
  charge: async (_params: unknown) => {},
  loading: false,
});

export const useCancelPlan = () => ({
  cancelPlan: async (_params?: unknown) => {},
  loading: false,
});

export const useDirectPaymentConvergence = () => {};

export const useHandleTrialUpgradeSetupRetry = (_status: string | null) => {};

export const useSetupIntentPayment = () => ({
  setupIntentPayment: async (_params?: unknown) => {},
  loading: false,
});

export const getNextMonth = () => '';
