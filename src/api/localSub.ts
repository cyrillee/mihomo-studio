// Authenticated admin API for NAS local subscription publishing,
// publication history (latest 10 revisions), token rotation, and revocation.

import { API_BASE_URL } from './client';
import type { ValidateResult } from './mihomo';

export interface LocalSubStatus {
  published: boolean;
  active: boolean;
  name?: string;
  url?: string;
  path?: string;
  baseUrlConfigured: boolean;
  publishedAt?: string;
  updatedAt?: string;
  revision: number;
  sizeBytes: number;
  sha256?: string;
}

export interface LocalSubHistoryItem {
  revision: number;
  name?: string;
  publishedAt: string;
  sizeBytes: number;
  sha256: string;
  current: boolean;
}

export interface LocalSubHistoryList {
  items: LocalSubHistoryItem[];
  activeRevision: number;
  maxEntries: number;
}

export interface LocalSubContent {
  config: string;
  name?: string;
  revision: number;
  publishedAt?: string;
  updatedAt?: string;
  sizeBytes: number;
  sha256: string;
  current?: boolean;
}

export type LocalPublishOutcome =
  | { kind: 'published'; subscription: LocalSubStatus; validation: ValidateResult }
  | {
      kind: 'validation_failed';
      preservedPrevious: boolean;
      validation: ValidateResult;
      message: string;
    }
  | { kind: 'error'; message: string };

function normalizeValidation(v?: ValidateResult): ValidateResult {
  return {
    valid: v?.valid ?? false,
    exitCode: v?.exitCode ?? 1,
    stdout: v?.stdout ?? '',
    stderr: v?.stderr ?? '',
    durationMs: v?.durationMs ?? 0,
    diagnostics: v?.diagnostics ?? [],
  };
}

export async function fetchLocalSubStatus(): Promise<LocalSubStatus | null> {
  try {
    const response = await fetch(`${API_BASE_URL}/api/v1/local-sub`, {
      credentials: 'same-origin',
    });
    if (!response.ok) return null;
    return (await response.json()) as LocalSubStatus;
  } catch {
    return null;
  }
}

export async function fetchLocalSubContent(): Promise<LocalSubContent> {
  const response = await fetch(`${API_BASE_URL}/api/v1/local-sub/content`, {
    headers: { Accept: 'application/json' },
    credentials: 'same-origin',
  });
  const body = (await response.json().catch(() => ({}))) as LocalSubContent & {
    error?: { message?: string };
  };
  if (!response.ok) {
    throw new Error(body.error?.message || `HTTP ${response.status}`);
  }
  return body;
}

export async function fetchLocalSubHistory(): Promise<LocalSubHistoryList> {
  const response = await fetch(`${API_BASE_URL}/api/v1/local-sub/history`, {
    headers: { Accept: 'application/json' },
    credentials: 'same-origin',
  });
  const body = (await response.json().catch(() => ({}))) as Partial<LocalSubHistoryList> & {
    error?: { message?: string };
  };
  if (!response.ok) {
    throw new Error(body.error?.message || `HTTP ${response.status}`);
  }
  return {
    items: Array.isArray(body.items) ? body.items : [],
    activeRevision: typeof body.activeRevision === 'number' ? body.activeRevision : 0,
    maxEntries: typeof body.maxEntries === 'number' ? body.maxEntries : 10,
  };
}

export async function fetchLocalSubRevision(revision: number): Promise<LocalSubContent> {
  if (!Number.isInteger(revision) || revision <= 0) {
    throw new Error('invalid revision');
  }
  const response = await fetch(`${API_BASE_URL}/api/v1/local-sub/history/${revision}`, {
    headers: { Accept: 'application/json' },
    credentials: 'same-origin',
  });
  const body = (await response.json().catch(() => ({}))) as LocalSubContent & {
    error?: { message?: string };
  };
  if (!response.ok) {
    throw new Error(body.error?.message || `HTTP ${response.status}`);
  }
  return body;
}

export async function publishLocalSub(
  config: string,
  name?: string,
): Promise<LocalPublishOutcome> {
  let response: Response;
  const trimmedName = name?.trim() ?? '';
  const payload = trimmedName ? { config, name: trimmedName } : { config };
  try {
    response = await fetch(`${API_BASE_URL}/api/v1/local-sub/publish`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
      credentials: 'same-origin',
      body: JSON.stringify(payload),
    });
  } catch {
    return { kind: 'error', message: 'network error' };
  }

  let body: {
    published?: boolean;
    preservedPrevious?: boolean;
    validation?: ValidateResult;
    subscription?: LocalSubStatus;
    error?: { code?: string; message?: string };
  } = {};
  try {
    body = (await response.json()) as typeof body;
  } catch {
    // Non-JSON response falls through to status message.
  }

  if (response.ok && body.published && body.subscription) {
    return {
      kind: 'published',
      subscription: body.subscription,
      validation: normalizeValidation(body.validation),
    };
  }

  if (response.status === 422 && body.validation) {
    return {
      kind: 'validation_failed',
      preservedPrevious: Boolean(body.preservedPrevious),
      validation: normalizeValidation(body.validation),
      message: body.error?.message || 'mihomo -t validation failed',
    };
  }

  if (response.status === 401 || body.error?.code === 'unauthorized') {
    return { kind: 'error', message: 'sign-in required' };
  }
  return {
    kind: 'error',
    message: body.error?.message || `HTTP ${response.status}`,
  };
}

export async function rotateLocalSub(): Promise<LocalSubStatus> {
  const response = await fetch(`${API_BASE_URL}/api/v1/local-sub/rotate`, {
    method: 'POST',
    headers: { Accept: 'application/json' },
    credentials: 'same-origin',
  });
  const body = (await response.json().catch(() => ({}))) as LocalSubStatus & {
    error?: { message?: string };
  };
  if (!response.ok) {
    throw new Error(body.error?.message || `HTTP ${response.status}`);
  }
  return body;
}

export async function revokeLocalSub(): Promise<LocalSubStatus> {
  const response = await fetch(`${API_BASE_URL}/api/v1/local-sub/revoke`, {
    method: 'POST',
    headers: { Accept: 'application/json' },
    credentials: 'same-origin',
  });
  const body = (await response.json().catch(() => ({}))) as LocalSubStatus & {
    error?: { message?: string };
  };
  if (!response.ok) {
    throw new Error(body.error?.message || `HTTP ${response.status}`);
  }
  return body;
}
