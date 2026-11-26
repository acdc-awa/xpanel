// Vue port of the official Cloudscape Design System components.
// Visual assets are vendored from @cloudscape-design/components@3.0.1401 (Apache-2.0).
import './styles'

export { default as CsIcon } from './Icon.vue'
export { default as CsSpinner } from './Spinner.vue'
export { default as CsButton } from './Button.vue'
export { default as CsIconButton } from './IconButton.vue'
export { default as CsBadge } from './Badge.vue'
export type { BadgeColor } from './Badge.vue'
export { default as CsStatusIndicator } from './StatusIndicator.vue'
export { default as CsBox } from './Box.vue'
export { default as CsSpaceBetween } from './SpaceBetween'
export { default as CsContainer } from './Container.vue'
export { default as CsHeader } from './Header.vue'
export { default as CsPage } from './Page.vue'
export { default as CsToolbar } from './Toolbar.vue'
export { default as CsPaginationBar } from './PaginationBar.vue'
export { default as CsColumnLayout } from './ColumnLayout'
export { default as CsGrid } from './Grid'
export type { GridDefinition, GridBreakpoint, GridBreakpointMapping } from './Grid'
export { default as CsBreadcrumbGroup } from './BreadcrumbGroup.vue'
export { default as CsTopNavigation } from './TopNavigation.vue'
export { default as CsSideNavigation } from './SideNavigation.vue'
export { default as CsAppLayout } from './AppLayout.vue'
export { default as CsAppToolbar } from './AppToolbar.vue'
export { provideDrawerHost, useDrawerHost, type DrawerHostContext } from './drawer-host'
export type { TopNavigationIdentity, TopNavigationUtility } from './top-navigation-utils'
export type {
  SideNavigationItem,
  SideNavigationFollowDetail,
  SideNavigationChangeDetail,
} from './side-navigation-utils'
export { default as CsSegmentedControl } from './SegmentedControl.vue'
export { default as CsTabs } from './Tabs.vue'
export { default as CsAlert } from './Alert.vue'
export { default as CsFlashItem } from './FlashItem.vue'
export { default as CsFlashbar } from './Flashbar.vue'
export { default as CsCopyToClipboard } from './CopyToClipboard.vue'
export { default as CsToastHost } from './ToastHost.vue'
export { default as CsMessageBoxHost } from './MessageBoxHost.vue'
export { toast } from './toast'
export { messageBox } from './messagebox'
export type { ToastItem, ToastOptions, ToastType } from './toast'
export type { MessageBoxAction, MessageBoxOptions, MessageBoxType } from './messagebox'
export { default as CsProgressBar } from './ProgressBar.vue'
export { default as CsExpandableSection } from './ExpandableSection.vue'
export { default as CsKeyValuePairs } from './KeyValuePairs.vue'
export { default as CsForm } from './Form.vue'
export { default as CsFormItem } from './FormItem.vue'
export { default as CsFormField } from './FormField.vue'
export type { FormFieldContextValue } from './form-field-context'
export { default as CsInput } from './Input.vue'
export { default as CsTextarea } from './Textarea.vue'
export type { TextareaResize } from './Textarea.vue'
export { default as CsInputNumber } from './InputNumber.vue'
export { default as CsSelect } from './Select.vue'
export { default as CsOption } from './Option.vue'
export { default as CsDatePicker } from './DatePicker.vue'
export { default as CsCheckbox } from './Checkbox.vue'
export { default as CsCheckboxGroup } from './CheckboxGroup.vue'
export { default as CsLink } from './Link.vue'
export { default as CsRadioGroup } from './RadioGroup.vue'
export { default as CsRadio } from './Radio.vue'
export { default as CsToggle } from './Toggle.vue'
export { default as CsPagination } from './Pagination.vue'
export { default as CsModal } from './Modal.vue'
export { default as CsDrawer } from './Drawer.vue'
export { default as CsPopover } from './Popover.vue'
export { default as CsTextFilter } from './TextFilter.vue'
export { default as CsTable } from './Table.vue'
export { default as CsTooltip } from './Tooltip.vue'
export { default as CsButtonDropdown } from './ButtonDropdown.vue'
export { default as CsLoading } from './Loading.vue'
export { default as CsLineChart } from './chart/LineChart.vue'
export { default as CsBarChart } from './chart/BarChart.vue'
export type {
  ChartSeries,
  ChartDatum,
  ChartProps,
  ChartDataTypes,
  BarSeries,
  LineSeries,
  YThresholdSeries,
  XThresholdSeries,
} from './chart/types'
export { default as CsCard } from './Card.vue'
export { default as CsCardGrid } from './CardGrid.vue'
export { default as CsCardFacts } from './CardFacts.vue'
export { default as CsCardFact } from './CardFact.vue'

export { default as CsSteps } from './Steps.vue'
export { default as CsDivider } from './Divider.vue'
export { default as CsEmpty } from './Empty.vue'
export { default as CsConfirmDialog } from './ConfirmDialog.vue'
export { default as CsSlider } from './Slider.vue'

export type { StatusType } from './StatusIndicator.vue'
export type { StepItem, StepsStatus } from './Steps.vue'
export type { BreadcrumbItem } from './BreadcrumbGroup.vue'
export type { SegmentedOption } from './SegmentedControl.vue'
export type { TabItem } from './Tabs.vue'
export type { FlashItemModel, FlashType, FlashbarI18nStrings } from './FlashItem.vue'
export type { KeyValuePair } from './KeyValuePairs.vue'
export type { TableColumn } from './Table.vue'
export type { CheckboxGroupOption } from './CheckboxGroup.vue'
export type { LinkFollowDetail } from './Link.vue'
export type {
  ButtonDropdownItem,
  ButtonDropdownMainAction,
  ButtonDropdownItemClickDetail,
} from './ButtonDropdown.vue'

// Official Cloudscape Board components (zero-dependency Vue port).
export { default as CsBoard } from './Board.vue'
export { default as CsBoardItem } from './BoardItem.vue'
export type {
  BoardColumns,
  BoardDensity,
  BoardItemSizeDefinition,
  BoardItemDefinition,
  BoardItemActions,
  BoardItemsChangeDetail,
  BoardItemI18nStrings,
} from './board-types'

// Dashboard grid (GridStack-backed) is defined in ./grid.
export { default as CsDashboardGrid } from './grid/CsDashboardGrid.vue'
export { default as CsDashboardWidget } from './grid/CsDashboardWidget.vue'
export type { WidgetDefinition, WidgetLayoutItem } from './grid/types'
export { WIDGET_DEFINITIONS, DEFAULT_LAYOUT, loadSavedLayout, saveLayout, resetLayout } from './grid/storage'
