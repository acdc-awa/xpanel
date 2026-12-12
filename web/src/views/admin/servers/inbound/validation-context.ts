import { inject, provide, type InjectionKey } from 'vue'

export type InboundTabId = 'settings' | 'protocol' | 'transport' | 'security' | 'sniffing' | 'advanced'

export interface FieldIssue {
  field: string
  tab: InboundTabId
  severity: 'error' | 'warning'
  kind: 'required' | 'format'
  message: string
}

export interface InboundValidationContext {
  fieldError: (field: string) => string | undefined
  fieldWarning: (field: string) => string | undefined
  touchField: (field: string) => void
}

const INBOUND_VALIDATION_KEY: InjectionKey<InboundValidationContext> = Symbol('inboundValidation')

const NOOP_CONTEXT: InboundValidationContext = {
  fieldError: () => undefined,
  fieldWarning: () => undefined,
  touchField: () => {},
}

export function provideInboundValidation(ctx: InboundValidationContext) {
  provide(INBOUND_VALIDATION_KEY, ctx)
}

export function useInboundValidation(): InboundValidationContext {
  return inject(INBOUND_VALIDATION_KEY, NOOP_CONTEXT)
}
