import { getNestedValue } from '../../../core/ir';
import type { ProxyNode } from '../../../core/ir';
import { isClearedValue } from '../../../core/ir/factory';
import { evaluateShowIf } from '../../../hooks/useConditionalField';
import type { FieldSchema } from '../../types';

export type ProxyValidationTranslate = (
  key: string,
  options?: Record<string, string | number>
) => string;

// Validates every applicable field in the schema against the draft before Save
// writes to the store. Inactive conditional fields (showIf evaluates to false)
// are skipped, while active fields remain validated even when their advanced
// section is collapsed in the modal.
export function validateProxyDraft(
  schema: FieldSchema[] | undefined,
  draft: ProxyNode,
  t: ProxyValidationTranslate
): string | null {
  const formValues = draft as unknown as Record<string, any>;

  for (const field of schema ?? []) {
    if (!evaluateShowIf(field.showIf, formValues)) {
      continue;
    }

    const value = getNestedValue(draft, field.fieldKey);
    const label = t(field.label);

    if (field.required && isClearedValue(value)) {
      return t('proxy.validation.fieldRequired', { label });
    }

    if ((field.type === 'number' || field.type === 'port') && !isClearedValue(value)) {
      if (typeof value !== 'number' || !Number.isFinite(value)) {
        return t('proxy.validation.fieldNumber', { label });
      }
      const min = field.min ?? (field.type === 'port' ? 1 : undefined);
      const max = field.max ?? (field.type === 'port' ? 65535 : undefined);
      if ((min !== undefined && value < min) || (max !== undefined && value > max)) {
        if (min !== undefined && max !== undefined) {
          return t('proxy.validation.fieldRange', { label, min, max });
        }
        if (min !== undefined) {
          return t('proxy.validation.fieldMin', { label, min });
        }
        return t('proxy.validation.fieldMax', { label, max: max! });
      }
    }

    if (field.pattern && !isClearedValue(value)) {
      let matches = false;
      try {
        matches = new RegExp(field.pattern).test(String(value));
      } catch {
        matches = false;
      }
      if (!matches) {
        return t('proxy.validation.fieldPattern', { label });
      }
    }
  }

  return null;
}
