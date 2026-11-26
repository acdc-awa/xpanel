import { computed, inject, provide, type ComputedRef, type InjectionKey } from 'vue'

export interface FormFieldContextValue {
  controlId?: string
  invalid?: boolean
  warning?: boolean
  ariaLabelledby?: string
  ariaDescribedby?: string
}

export const FORM_FIELD_CONTEXT_KEY: InjectionKey<ComputedRef<FormFieldContextValue>> =
  Symbol('csFormFieldContext')

export function provideFormFieldContext(value: ComputedRef<FormFieldContextValue>) {
  provide(FORM_FIELD_CONTEXT_KEY, value)
}

export function joinIds(...parts: Array<string | undefined | null | false>): string | undefined {
  const filtered = parts.filter((part): part is string => Boolean(part && part.trim()))
  return filtered.length ? filtered.join(' ') : undefined
}

export interface FormFieldControlOverrides {
  controlId?: string
  invalid?: boolean
  warning?: boolean
  ariaLabelledby?: string
  ariaDescribedby?: string
  ariaLabel?: string
}

/**
 * 消费外层 CsFormField 注入的上下文；组件自身显式传入的 prop（非 undefined）优先于上下文。
 */
export function useFormFieldContext(getOverrides: () => FormFieldControlOverrides) {
  const parent = inject(FORM_FIELD_CONTEXT_KEY, undefined)

  return computed<FormFieldContextValue>(() => {
    const overrides = getOverrides()
    const ctx = parent?.value ?? {}

    // 若控件显式传了 ariaLabel 且未显式传 ariaLabelledby，不让 FormField 的 label 覆盖 ariaLabel。
    const ariaLabelledby =
      overrides.ariaLabel && overrides.ariaLabelledby === undefined
        ? undefined
        : (overrides.ariaLabelledby ?? ctx.ariaLabelledby)

    return {
      controlId: overrides.controlId ?? ctx.controlId,
      invalid: overrides.invalid ?? ctx.invalid ?? false,
      warning: overrides.warning ?? ctx.warning ?? false,
      ariaLabelledby,
      ariaDescribedby: overrides.ariaDescribedby ?? ctx.ariaDescribedby,
    }
  })
}
