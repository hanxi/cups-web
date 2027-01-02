<template>
  <div class="p-3 sm:p-4 md:p-6 max-w-5xl mx-auto space-y-4">
    <div class="flex items-center justify-between gap-2 flex-wrap">
      <h1 class="text-lg font-bold flex items-center gap-2">
        <UIcon name="i-lucide-scan-line" class="w-5 h-5 text-primary" /> {{ t('ui.scan') }} </h1>
      <div class="flex items-center gap-2">
        <UButton
          variant="ghost"
          size="xs"
          icon="i-lucide-refresh-cw"
          :loading="loadingDevices"
          @click="loadDevices(true)"
        >{{ t('ui.refresh_devices') }}</UButton>
      </div>
    </div>

    <UAlert
      color="neutral"
      variant="soft"
      icon="i-lucide-info"
      :title="t('ui.usage')"
      :description="t('ui.the_aio_image_includes_scanimage_and_several_sane_backends_zero')"
    />

    <UCard>
      <template #header>
        <div class="flex items-center gap-2 text-sm font-medium">
          <UIcon name="i-lucide-settings-2" class="w-4 h-4" /> {{ t('ui.scan_settings') }} </div>
      </template>
      <div class="space-y-3">
        <UFormField :label="t('ui.device')" required>
          <div class="flex gap-2 items-center">
            <USelect
              v-model="form.device"
              :items="deviceGroups"
              value-key="value"
              label-key="label"
              :placeholder="t('ui.refresh_the_device_list_first')"
              class="min-w-0 flex-1"
              icon="i-lucide-scanner"
            >
              <template #item-trailing="{ item }">
                <UIcon
                  v-if="item.statusIcon"
                  :name="item.statusIcon"
                  class="w-3.5 h-3.5 animate-spin text-muted shrink-0"
                />
              </template>
            </USelect>
            <UBadge
              v-if="currentDeviceStatusVisible"
              :color="currentDeviceStatusColor"
              variant="subtle"
              size="sm"
              class="shrink-0"
            >
              <UIcon
                v-if="currentDeviceStatusIcon"
                :name="currentDeviceStatusIcon"
                class="w-3.5 h-3.5 animate-spin"
              />
              <template v-else>{{ currentDeviceStatusLabel }}</template>
            </UBadge>
          </div>
          <template #help>
            <span v-if="!devices.length && !loadingDevices" class="text-warning"> {{ t('ui.no_devices_detected_check_that_the_scanner_is_on_and') }} </span>
            <span v-else-if="loadingDevices">{{ t('ui.checking') }}</span>
            <span v-else-if="currentDeviceUnavailable" class="text-error"> {{ t('ui.scan_device_unavailable_hint') }} </span>
          </template>
        </UFormField>

        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <UFormField :label="t('ui.mode')">
            <USelect class="w-full" v-model="form.mode" :items="modeItems" value-key="value" label-key="label" />
          </UFormField>
          <UFormField :label="t('ui.resolution_dpi')">
            <USelect class="w-full" v-model="form.resolution" :items="resolutionSelectItems" value-key="value" label-key="label" />
            <UInput
              v-if="form.resolution === 'custom'"
              v-model="customResolution"
              type="number"
              :min="50"
              :max="4800"
              placeholder="50 - 4800"
              class="mt-2 w-full"
            />
          </UFormField>
          <UFormField :label="t('ui.output_format')">
            <USelect class="w-full" v-model="form.format" :items="formatItems" value-key="value" label-key="label" />
          </UFormField>
        </div>

        <UFormField v-if="sourceItems.length > 1" :label="t('ui.source')">
          <USelect class="w-full" v-model="form.source" :items="sourceItems" value-key="value" label-key="label" />
          <template #help>{{ t('ui.single_page_scanning_adf_and_duplex_are_not_supported_yet') }}</template>
        </UFormField>

        <UFormField v-if="form.format === 'pdf' && !sourceIsAdf" :label="t('ui.scan_mode')">
          <UCheckbox v-model="form.manualPages" :label="t('ui.scan_manual_pages')" />
          <template #hint>{{ t('ui.scan_manual_pages_help') }}</template>
        </UFormField>

        <UFormField v-if="needsPageCount" :label="t('ui.scan_pages')" :hint="t('ui.scan_adf_pages_help')">
          <UInput v-model.number="form.pages" type="number" :min="1" :max="50" step="1" />
        </UFormField>

        <!-- 高级设置折叠区：只在设备上报亮度/对比度时出现，沿用打印页的折叠写法 -->
        <div v-if="hasDeviceAdjustments" class="border-t border-default pt-2">
          <button
            type="button"
            class="flex items-center gap-1.5 w-full text-xs sm:text-sm text-primary hover:text-primary/80 transition cursor-pointer py-1"
            @click="showAdvancedSettings = !showAdvancedSettings"
          >
            <UIcon
              name="i-lucide-chevron-right"
              class="w-3.5 h-3.5 transition-transform duration-200 shrink-0"
              :class="showAdvancedSettings ? 'rotate-90' : ''"
            />
            <span class="font-medium">{{ t('ui.advanced_options') }}</span>
          </button>
          <div v-show="showAdvancedSettings" class="space-y-3 pt-2">
            <div v-for="item in adjustmentItems" :key="item.key" class="space-y-1">
              <div class="flex items-center gap-2 sm:gap-3 flex-wrap">
                <span class="text-sm w-16 sm:w-20 shrink-0">{{ item.label }}</span>
                <template v-if="item.option.type === 'range'">
                  <USlider
                    :model-value="Number(form[item.key])"
                    :min="item.option.min"
                    :max="item.option.max"
                    :step="item.option.step"
                    :disabled="item.disabled"
                    class="flex-1 min-w-32"
                    @update:model-value="setLevel(item.key, $event)"
                  />
                  <span class="text-sm tabular-nums w-8 text-right shrink-0">{{ form[item.key] }}</span>
                </template>
                <USelect
                  v-else
                  :model-value="form[item.key]"
                  :items="item.option.items"
                  value-key="value"
                  label-key="label"
                  :disabled="item.disabled"
                  class="flex-1"
                  @update:model-value="setLevel(item.key, $event)"
                />
                <UButton
                  variant="ghost"
                  size="xs"
                  :disabled="item.disabled"
                  @click="resetLevel(item.key)"
                >{{ t('ui.scan_restore_default') }}</UButton>
              </div>
              <p v-if="item.key === 'contrast' && contrastDisabled" class="text-xs text-muted pl-16 sm:pl-20">{{ t('ui.scan_lineart_contrast_hint') }}</p>
            </div>
          </div>
        </div>

        <UFormField :label="t('ui.filename_optional')">
          <UInput v-model="form.filename" :placeholder="t('ui.scan_generated_automatically_if_blank')" />
          <template #hint>{{ t('ui.scan_filename_help') }}</template>
        </UFormField>

        <div class="flex justify-end gap-2 pt-2">
          <UButton
            size="sm"
            color="primary"
            icon="i-lucide-play"
            :loading="starting || currentJob?.status === 'running'"
            :disabled="startDisabled"
            @click="startScan"
          >
            {{ currentJob?.status === 'running' ? t('ui.scanning') : t('ui.start_scanning') }}
          </UButton>
          <UButton
            v-if="currentJob?.status === 'running' || currentJob?.status === 'awaiting_page'"
            size="sm"
            color="error"
            variant="ghost"
            icon="i-lucide-x"
            @click="cancelCurrentJob"
          >{{ t('ui.cancel') }}</UButton>
        </div>
      </div>
    </UCard>

    <!-- 当前任务日志/状态 -->
    <UCard v-if="currentJob">
      <template #header>
        <div class="flex items-center gap-2">
          <UIcon
            :name="jobStatusIcon(currentJob.status)"
            :class="['w-4 h-4', currentJob.status === 'running' ? 'animate-spin text-primary' : jobStatusColor(currentJob.status)]"
          />
          <span class="text-sm font-medium">{{ t('ui.current_scan_job') }}</span>
          <UBadge :color="jobBadgeColor(currentJob.status)" variant="subtle" size="sm">
            {{ jobStatusLabel(currentJob.status) }}
          </UBadge>
        </div>
      </template>
      <div class="space-y-2">
        <div class="text-xs text-muted flex flex-wrap gap-x-4 gap-y-0.5">
          <span>ID:{{ currentJob.id }}</span>
          <span>{{ t('ui.device_2') }}{{ currentJob.device }}</span>
          <span>{{ localizeScanValue('mode', currentJob.mode) }} / {{ currentJob.resolution }}dpi / {{ currentJob.format }}</span>
          <span v-if="currentJob.filename">{{ t('ui.file_2') }}{{ currentJob.filename }}</span>
          <span v-if="currentJob.sizeBytes">{{ t('ui.size') }}{{ formatSize(currentJob.sizeBytes) }}</span>
          <span v-if="currentJob.pagesTotal">{{ t('ui.scan_pages_progress', { p0: currentJob.pagesDone || 0, p1: currentJob.pagesTotal }) }}</span>
        </div>
        <div v-if="currentJob.error" class="text-sm text-error">{{ translateError(currentJob.error) }}</div>
        <pre v-if="currentJob.log" class="text-xs bg-elevated/60 border border-default rounded p-2 max-h-48 overflow-auto whitespace-pre-wrap">{{ currentJob.log }}</pre>

        <!-- 平板逐页确认:等待换纸 -->
        <div v-if="currentJob.status === 'awaiting_page'" class="space-y-2 rounded-lg border border-primary/40 bg-primary/5 p-3">
          <div class="text-sm">
            {{ t('ui.scan_await_hint', { p0: currentJob.pageCount || currentJob.pagesDone || 1 }) }}
          </div>
          <img
            :src="`/api/scan/jobs/${currentJob.id}/pages/${currentJob.pageCount || 1}/preview?t=${previewTick}`"
            :alt="t('ui.scan_next_page')"
            class="max-h-56 w-auto rounded border border-default object-contain"
          />
          <div class="flex flex-wrap gap-2">
            <UButton size="sm" color="primary" icon="i-lucide-arrow-right" :loading="confirming" @click="sendContinue('next')">
              {{ t('ui.scan_next_page') }}
            </UButton>
            <UButton size="sm" variant="subtle" icon="i-lucide-rotate-ccw" :loading="confirming" @click="sendContinue('rescan')">
              {{ t('ui.scan_rescan_page') }}
            </UButton>
            <UButton size="sm" color="success" icon="i-lucide-check" :loading="confirming" @click="sendContinue('finish')">
              {{ t('ui.scan_finish_pages') }}
            </UButton>
          </div>
        </div>

        <div v-if="currentJob.status === 'finalizing'" class="text-sm text-primary flex items-center gap-2">
          <UIcon name="i-lucide-loader-circle" class="w-4 h-4 animate-spin" /> {{ t('ui.scan_finalizing') }}
        </div>
      </div>
    </UCard>

    <!-- 历史记录 -->
    <div class="flex items-center justify-between gap-2 pt-2">
      <div class="text-sm font-medium flex items-center gap-2">
        <UIcon name="i-lucide-history" class="w-4 h-4" /> {{ t('ui.scan_history') }} </div>
      <UButton variant="ghost" size="xs" icon="i-lucide-refresh-cw" :loading="loadingRecords" @click="loadRecords">{{ t('ui.refresh') }}</UButton>
    </div>

    <div v-if="loadingRecords" class="flex items-center justify-center py-8 text-muted gap-2">
      <UIcon name="i-lucide-loader-circle" class="w-5 h-5 animate-spin" /> {{ t('ui.loading') }} </div>
    <div v-else-if="!records.length" class="text-center py-12 text-muted">
      <UIcon name="i-lucide-scan-line" class="w-10 h-10 mx-auto mb-2 opacity-40" />
      <div>{{ t('ui.no_scan_history_yet') }}</div>
    </div>
    <div v-else class="space-y-2">
      <UCard v-for="rec in records" :key="rec.id" class="overflow-hidden">
        <div class="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2">
          <div class="min-w-0 space-y-1">
            <div class="flex items-center gap-2 flex-wrap">
              <span class="font-medium truncate">{{ rec.filename }}</span>
              <UBadge :color="jobBadgeColor(rec.status)" variant="subtle" size="sm">{{ jobStatusLabel(rec.status) }}</UBadge>
              <UBadge color="neutral" variant="outline" size="sm">{{ rec.format.toUpperCase() }}</UBadge>
            </div>
            <div class="text-xs text-muted flex flex-wrap gap-x-4 gap-y-0.5">
              <span>{{ rec.username }}</span>
              <span>{{ rec.device }}</span>
              <span>{{ localizeScanValue('mode', rec.mode) }} / {{ rec.resolution }}dpi</span>
              <span v-if="rec.pages > 1">{{ t('ui.scan_pages_count', { p0: rec.pages }) }}</span>
              <span v-if="rec.sizeBytes">{{ formatSize(rec.sizeBytes) }}</span>
              <span>{{ formatTime(rec.createdAt) }}</span>
            </div>
            <div v-if="rec.errMsg" class="text-xs text-error truncate">{{ t('ui.error') }}{{ translateError(rec.errMsg) }}</div>
          </div>
          <div class="flex items-center gap-1 flex-shrink-0">
            <UButton
              v-if="rec.status === 'succeeded'"
              size="xs"
              variant="ghost"
              icon="i-lucide-eye"
              @click="openPreview(rec)"
            >{{ t('ui.preview') }}</UButton>
            <UButton
              v-if="rec.status === 'succeeded'"
              size="xs"
              variant="ghost"
              icon="i-lucide-download"
              @click="download(rec)"
            >{{ t('ui.download') }}</UButton>
            <UButton
              size="xs"
              variant="ghost"
              color="error"
              icon="i-lucide-trash-2"
              @click="confirmDelete(rec)"
            >{{ t('ui.delete') }}</UButton>
          </div>
        </div>
      </UCard>
    </div>

    <!-- 扫描件预览：图片直接显示，PDF 复用打印预览组件 -->
    <UModal v-model:open="previewOpen" :title="previewRecord?.filename || t('ui.preview')" :ui="{ content: 'max-w-4xl' }">
      <template #content>
        <div class="flex flex-col max-h-[85vh]">
          <div class="p-4 pb-3 border-b border-default shrink-0 flex items-center justify-between gap-2">
            <div class="flex items-center gap-2 min-w-0">
              <UIcon name="i-lucide-eye" class="w-5 h-5 shrink-0" />
              <h3 class="text-base font-semibold truncate">{{ previewRecord?.filename || t('ui.preview') }}</h3>
            </div>
            <UButton :aria-label="t('accessibility.close')" variant="ghost" size="xs" icon="i-lucide-x" @click="closePreview" />
          </div>
          <div class="flex-1 overflow-auto p-4">
            <div v-if="previewLoading" class="flex items-center justify-center py-12 gap-2 text-muted">
              <UIcon name="i-lucide-loader-circle" class="w-5 h-5 animate-spin" /> {{ t('ui.loading') }}
            </div>
            <div v-else-if="previewError" class="text-sm text-error text-center py-12">{{ previewError }}</div>
            <img
              v-else-if="previewType === 'image' && previewUrl"
              :src="previewUrl"
              :alt="previewRecord?.filename || t('ui.preview')"
              class="max-w-full max-h-[70vh] mx-auto object-contain"
            />
            <PrintPreview
              v-else-if="previewType === 'pdf' && previewUrl"
              :preview-url="previewUrl"
              preview-type="pdf"
              :paper-size-label="previewRecord?.filename || ''"
              :paper-preview-style="{ aspectRatio: '210 / 297' }"
            />
          </div>
          <div class="flex justify-end gap-2 p-4 pt-3 border-t border-default shrink-0">
            <UButton variant="ghost" @click="closePreview">{{ t('ui.close') }}</UButton>
            <UButton
              v-if="previewRecord?.status === 'succeeded'"
              color="primary"
              icon="i-lucide-download"
              @click="download(previewRecord)"
            >{{ t('ui.download') }}</UButton>
          </div>
        </div>
      </template>
    </UModal>
  </div>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import { ref, computed, onMounted, onBeforeUnmount, watch } from 'vue'
import { apiFetch, readError } from '../utils/api'
import { translateError } from '../utils/translate-error.js'
import PrintPreview from '../components/print/PrintPreview.vue'

const { t, te, locale, n } = useI18n()

// 后端上报的 source/mode 是设备自定义字符串，能在文案表里找到就翻译，未知值原样显示。
const localizeScanValue = (kind, value) => {
  if (!value) return value
  const key = `ui.scan_${kind}_${String(value).toLowerCase().replace(/[^a-z0-9]+/g, '_')}`
  return te(key) ? t(key) : value
}

const emit = defineEmits(['logout'])
const toast = useToast()

const devices = ref([])
const loadingDevices = ref(false)
const records = ref([])
const loadingRecords = ref(false)
const currentJob = ref(null)
const isActiveScan = status => ['running', 'awaiting_page', 'finalizing'].includes(status)
const scanActive = computed(() => isActiveScan(currentJob.value?.status))
const starting = ref(false)
const confirming = ref(false)
const previewTick = ref(0)
let pollTimer = null

// 扫描页可见期间每 5 秒刷新一次设备清单与可用性状态（issue #165 第四部分）。
const DEVICE_POLL_INTERVAL_MS = 5000
let devicePollTimer = null
let devicesRequestSeq = 0
let devicePollBusy = false
// 首屏 bootstrap 已经带回默认设备的选项，默认选中设备时不再触发 watch 重新拉取。
let suppressDeviceOptionsLoad = false

// 刷新恢复:把当前未结束的 jobId 存本地,刷新后自动续接轮询。
const ACTIVE_SCAN_JOB_KEY = 'scan_active_job_id'

// 上次扫描设置:按设备名各存一条,提交成功后写入,打开设备选项后按当前能力过滤填入。
const SCAN_SETTINGS_KEY_PREFIX = 'scan_settings_last:'

function scanSettingsKey(device) {
  return `${SCAN_SETTINGS_KEY_PREFIX}${device}`
}

function readRememberedScanSettings(device) {
  if (!device) return null
  try {
    const raw = localStorage.getItem(scanSettingsKey(device))
    if (!raw) return null
    const parsed = JSON.parse(raw)
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : null
  } catch (e) {
    // 本地存储不可用或内容损坏时按没有记住处理。
    return null
  }
}

function rememberScanSettings(device, settings) {
  if (!device) return
  try {
    localStorage.setItem(scanSettingsKey(device), JSON.stringify(settings))
  } catch (e) {
    // 本地存储不可用时不影响本次扫描。
  }
}

const form = ref({
  device: '',
  mode: 'Color',
  resolution: '300',
  source: '',
  format: 'png',
  manualPages: false,
  pages: 1,
  filename: '',
  brightness: null,
  contrast: null
})

// 模式下拉按设备上报的列表生成；设备没上报时退回旧的固定三项。
const DEFAULT_MODE_VALUES = ['Color', 'Gray', 'Lineart']
const deviceModeValues = ref(null)
const modeItems = computed(() => (deviceModeValues.value?.length ? deviceModeValues.value : DEFAULT_MODE_VALUES)
  .map(value => ({ value, label: localizeScanValue('mode', value) })))

// 设备上报的亮度/对比度范围。值为 null 表示设备没上报,界面上不显示对应行。
const advancedOptions = ref({ brightness: null, contrast: null })
const showAdvancedSettings = ref(false)
const contrastDisabled = computed(() => String(form.value.mode || '').toLowerCase() === 'lineart')
const hasDeviceAdjustments = computed(() => !!(advancedOptions.value.brightness || advancedOptions.value.contrast))
const adjustmentItems = computed(() => [
  { key: 'brightness', label: t('ui.scan_brightness'), disabled: false },
  { key: 'contrast', label: t('ui.scan_contrast'), disabled: contrastDisabled.value }
].map(item => ({ ...item, option: advancedOptions.value[item.key] })).filter(item => item.option))
// 分辨率默认档位:/api/scan/options 拉取失败或设备未上报 resolution 时兜底。
const DEFAULT_RESOLUTION_ITEMS = computed(() => ([
  { value: '75', label: '75 dpi' },
  { value: '100', label: '100 dpi' },
  { value: '150', label: '150 dpi' },
  { value: '200', label: '200 dpi' },
  { value: '300', label: t('ui.option_300_dpi_recommended') },
  { value: '600', label: t('ui.option_600_dpi_high_quality') }
]))
// 设备上报档位优先(issue #114):list 型直接用枚举值(如 M1005 含 1200),
// range 型由 min/default/max 生成;末尾始终追加「自定义…」。
const deviceResolutionItems = ref(null)
const resolutionSelectItems = computed(() => [
  ...(deviceResolutionItems.value
    ? deviceResolutionItems.value.map(item => ({ ...item, label: item.isDefault ? t('ui.dpi_device_default', { p0: item.value }) : `${item.value} dpi` }))
    : DEFAULT_RESOLUTION_ITEMS.value),
  { value: 'custom', label: t('ui.custom') }
])
// 选「自定义…」时的数值输入;前端按后端 parseResolution 同样的 50..4800 校验。
const customResolution = ref('')
const adfFormats = ref([])
const formatItems = computed(() => ([
  { value: 'png', label: t('ui.png_lossless_bitmap') },
  { value: 'jpeg', label: t('ui.jpeg_smaller_bitmap') },
  { value: 'pdf', label: t('ui.pdf_single_page_lossless') }
]).filter(item => !sourceIsAdf.value || !adfFormats.value.length || adfFormats.value.includes(item.value)))
// 动态从 /api/scan/options 拉;后端返回不足时用默认单项 Flatbed 兜底。
const deviceSources = ref([])
const sourceItems = computed(() => deviceSources.value.length
  ? deviceSources.value.map(value => ({ value, label: localizeScanValue('source', value) }))
  : [{ value: '', label: t('ui.default') }])

// 设备可用性标识：可用的显示「可用」、不可用的显示「不可用」、正在检查的显示
// 旋转加载图标；不显示原因（issue #165 第四部分）。
const scanDeviceStatusLabel = (status) => ({
  available: t('ui.scan_device_status_available'),
  unavailable: t('ui.scan_device_status_unavailable')
}[status] || '')
const scanDeviceStatusIcon = (status) => status === 'checking' ? 'i-lucide-loader-circle' : ''
const scanDeviceStatusColor = (status) => ({
  available: 'success',
  unavailable: 'error',
  checking: 'neutral'
}[status] || 'neutral')

const deviceGroups = computed(() => {
  const groups = new Map([
    ['available', []], ['checking', []], ['unknown', []], ['unavailable', []]
  ])
  for (const d of devices.value) {
    const items = groups.get(d.status) ?? groups.get('unknown')
    items.push({
      value: d.name,
      label: d.model ? `${d.vendor || ''} ${d.model}`.trim() + ` — ${d.name}` : d.name,
      statusIcon: scanDeviceStatusIcon(d.status)
    })
  }
  const result = []
  for (const [status, items] of groups) {
    if (!items.length) continue
    const title = scanDeviceStatusLabel(status) || t(status === 'checking' ? 'ui.checking' : 'ui.unknown')
    result.push([{ type: 'label', label: `${title} (${items.length})` }, ...items])
  }
  return result
})

const currentDevice = computed(() => devices.value.find(d => d.name === form.value.device) || null)
const currentDeviceStatus = computed(() => currentDevice.value?.status || '')
const currentDeviceStatusLabel = computed(() => scanDeviceStatusLabel(currentDeviceStatus.value))
const currentDeviceStatusIcon = computed(() => scanDeviceStatusIcon(currentDeviceStatus.value))
const currentDeviceStatusColor = computed(() => scanDeviceStatusColor(currentDeviceStatus.value))
const currentDeviceStatusVisible = computed(() => !!(currentDeviceStatusLabel.value || currentDeviceStatusIcon.value))
const currentDeviceUnavailable = computed(() => currentDeviceStatus.value === 'unavailable')

// 送稿器来源自动连扫,不需要逐页确认选项(与后端 isAdfSource 同语义)。
const sourceIsAdf = computed(() => {
  const s = String(form.value.source || '').toLowerCase()
  return s.includes('adf') || s.includes('feeder')
})

watch(formatItems, items => {
  if (items.length && !items.some(item => item.value === form.value.format)) {
    form.value.format = items[0].value
  }
})

const loadingOptions = ref(false)
// 选中设备不可用时不允许开始扫描（状态最多滞后一轮，用刷新按钮可立即更新）。
const startDisabled = computed(() => !form.value.device || loadingOptions.value || scanActive.value || currentDeviceUnavailable.value)
const nativePDF = ref(false)
const needsPageCount = computed(() => form.value.format === 'pdf' && sourceIsAdf.value && !nativePDF.value)

function formatSize(bytes) {
  if (!bytes) return ''
  const units = ['B', 'KB', 'MB', 'GB']
  let size = bytes
  let i = 0
  while (size >= 1024 && i < units.length - 1) { size /= 1024; i++ }
  return `${n(size, { minimumFractionDigits: 1, maximumFractionDigits: 1 })} ${units[i]}`
}
function formatTime(iso) {
  if (!iso) return '—'
  try {
    const date = new Date(iso)
    return Number.isNaN(date.getTime()) ? iso : date.toLocaleString(locale.value)
  } catch { return iso }
}
function jobStatusLabel(s) {
  return {
    running: t('ui.scanning_2'),
    awaiting_page: t('ui.scan_await_label'),
    finalizing: t('ui.scan_finalizing'),
    succeeded: t('ui.completed'),
    failed: t('ui.failed'),
    cancelled: t('ui.cancelled')
  }[s] || s
}
function jobBadgeColor(s) {
  return {
    running: 'primary',
    awaiting_page: 'warning',
    finalizing: 'primary',
    succeeded: 'success',
    failed: 'error',
    cancelled: 'warning'
  }[s] || 'neutral'
}
function jobStatusIcon(s) {
  return {
    running: 'i-lucide-loader-circle',
    awaiting_page: 'i-lucide-file-clock',
    finalizing: 'i-lucide-loader-circle',
    succeeded: 'i-lucide-check-circle',
    failed: 'i-lucide-x-circle',
    cancelled: 'i-lucide-slash'
  }[s] || 'i-lucide-circle'
}
function jobStatusColor(s) {
  return {
    awaiting_page: 'text-warning',
    succeeded: 'text-success',
    failed: 'text-error',
    cancelled: 'text-warning'
  }[s] || 'text-muted'
}

async function fetchScanDevices(force) {
  // 挂载/轮询默认读服务端清单（立即返回）；点【刷新设备】才 force=1 重新发现。
  const url = force ? '/api/scan/devices?force=1' : '/api/scan/devices'
  const resp = await apiFetch(url, {}, () => emit('logout'))
  if (!resp.ok) throw new Error(await readError(resp))
  const data = await resp.json()
  return data.devices || []
}

// 首屏默认设备（#173）：优先可用设备，其次非不可用设备，最后第一台。
// 与后端 bootstrap 的 defaultScanBootstrapDevice 规则一致，首屏选项才能直接复用。
function defaultScanDeviceName(list) {
  return (list.find(d => d.status === 'available') ?? list.find(d => d.status !== 'unavailable') ?? list[0])?.name || ''
}

function applyScanDevices(list) {
  devices.value = list
  if (!devices.value.some(d => d.name === form.value.device)) {
    form.value.device = defaultScanDeviceName(list)
    return true
  }
  return false
}

async function loadDevices(force = false) {
  const request = ++devicesRequestSeq
  loadingDevices.value = true
  try {
    const list = await fetchScanDevices(force)
    if (request !== devicesRequestSeq) return
    const changed = applyScanDevices(list)
    // 刷新按钮会清空服务端的设备选项缓存，当前设备还在列表里时重新拉一次选项。
    if (!changed && force) await loadOptions(form.value.device)
  } catch (e) {
    if (request === devicesRequestSeq) {
      toast.add({ title: t('ui.could_not_load_devices'), description: e.message, color: 'error', icon: 'i-lucide-x-circle' })
    }
  } finally {
    loadingDevices.value = false
  }
}

// 页面可见期间每 5 秒拉一次设备清单；状态的推进由服务端清单模型驱动。
async function pollDevices() {
  if (devicePollBusy || loadingDevices.value) return
  const request = ++devicesRequestSeq
  devicePollBusy = true
  try {
    const list = await fetchScanDevices(false)
    if (request !== devicesRequestSeq) return
    applyScanDevices(list)
  } catch (e) {
    // 后台轮询失败静默处理，下一轮再试，避免每 5 秒弹一次错误提示。
  } finally {
    devicePollBusy = false
  }
}

function stopDevicePolling() {
  if (devicePollTimer) {
    clearInterval(devicePollTimer)
    devicePollTimer = null
  }
}

function startDevicePolling() {
  if (devicePollTimer) return
  if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return
  devicePollTimer = setInterval(() => {
    if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
      stopDevicePolling()
      return
    }
    pollDevices()
  }, DEVICE_POLL_INTERVAL_MS)
}

function handleVisibilityChange() {
  if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
    stopDevicePolling()
    return
  }
  startDevicePolling()
  pollDevices()
}

// 把设备上报的亮度/对比度整理成控件描述:range 用滑块,list 用下拉。
function parseLevelOption(opt) {
  if (!opt) return null
  if (opt.type === 'range') {
    const min = Number(opt.min)
    const max = Number(opt.max)
    const step = Number(opt.step)
    if (!Number.isFinite(min) || !Number.isFinite(max) || max < min) return null
    const def = Number(opt.default)
    return {
      type: 'range',
      min,
      max,
      step: Number.isFinite(step) && step > 0 ? step : 1,
      default: Number.isFinite(def) && def >= min && def <= max ? def : min
    }
  }
  if (opt.type === 'list' && opt.values?.length) {
    // 提交字段是整数,设备用枚举表示亮度时只接受纯数字选项。
    if (!opt.values.every(value => Number.isInteger(Number(value)))) return null
    return {
      type: 'list',
      values: opt.values,
      default: opt.values.includes(opt.default) ? opt.default : opt.values[0],
      items: opt.values.map(value => ({ value, label: String(value) }))
    }
  }
  return null
}

function setLevel(key, value) {
  const option = advancedOptions.value[key]
  if (!option) return
  if (option.type === 'range') {
    const num = Number(value)
    if (!Number.isFinite(num)) return
    form.value[key] = Math.min(option.max, Math.max(option.min, Math.round(num)))
    return
  }
  form.value[key] = String(value)
}

function resetLevel(key) {
  const option = advancedOptions.value[key]
  if (!option) return
  form.value[key] = option.default
}

// 值等于设备默认值时提交不带该字段;否则带整数。
function levelPayload(key) {
  const option = advancedOptions.value[key]
  if (!option) return undefined
  if (key === 'contrast' && contrastDisabled.value) return undefined
  const value = Number(form.value[key])
  if (!Number.isInteger(value)) return undefined
  if (option.type === 'range' && (value < option.min || value > option.max)) return undefined
  if (option.type === 'list' && !option.values.map(String).includes(String(form.value[key]))) return undefined
  if (String(form.value[key]) === String(option.default)) return undefined
  return value
}

// 恢复的亮度/对比度也要符合设备当前上报的范围或枚举;不合法时返回 null。
function rememberedLevelValue(option, value) {
  if (value === null || value === undefined || value === '') return null
  if (option.type === 'range') {
    const num = Number(value)
    return Number.isInteger(num) && num >= option.min && num <= option.max ? num : null
  }
  if (option.type === 'list') {
    const text = String(value)
    return option.values.map(String).includes(text) ? text : null
  }
  return null
}

// 设备选项及其默认值处理完后调用:只填设备当前支持的值,其余保持默认。
function applyRememberedScanSettings(device) {
  const saved = readRememberedScanSettings(device)
  if (!saved) return
  // 模式只填设备上报列表里的值;设备不上报模式时保留当前回落结果。
  if (typeof saved.mode === 'string' && deviceModeValues.value?.includes(saved.mode)) {
    form.value.mode = saved.mode
  }
  // 分辨率在档位里直接选;不在档位里但落在 50..4800 的整数按自定义值填。
  if (typeof saved.resolution === 'string' || typeof saved.resolution === 'number') {
    const resolution = String(saved.resolution)
    const resolutionValues = (deviceResolutionItems.value || DEFAULT_RESOLUTION_ITEMS.value).map(item => item.value)
    if (resolutionValues.includes(resolution)) {
      form.value.resolution = resolution
    } else if (/^\d+$/.test(resolution)) {
      const num = Number(resolution)
      if (Number.isInteger(num) && num >= 50 && num <= 4800) {
        form.value.resolution = 'custom'
        customResolution.value = resolution
      }
    }
  }
  // 来源只填设备上报列表里的值。
  if (typeof saved.source === 'string' && deviceSources.value.includes(saved.source)) {
    form.value.source = saved.source
  }
  // 亮度/对比度:设备上报了这一项且值在范围内才填。
  for (const key of ['brightness', 'contrast']) {
    const option = advancedOptions.value[key]
    if (!option) continue
    const value = rememberedLevelValue(option, saved[key])
    if (value !== null) form.value[key] = value
  }
  // 格式按来源过滤后的可选项填,逐页确认直接恢复。
  if (typeof saved.format === 'string' && formatItems.value.some(item => item.value === saved.format)) {
    form.value.format = saved.format
  }
  if (typeof saved.manualPages === 'boolean') {
    form.value.manualPages = saved.manualPages
  }
}

let optionsRequest = 0

// 清空上一台设备带来的选项状态；切换设备与首屏应用选项前共用。
function resetDeviceOptions() {
  deviceSources.value = []
  deviceResolutionItems.value = null
  deviceModeValues.value = null
  if (!modeItems.value.some(item => item.value === form.value.mode)) {
    form.value.mode = modeItems.value[0].value
  }
  advancedOptions.value = { brightness: null, contrast: null }
  form.value.brightness = null
  form.value.contrast = null
  if (!resolutionSelectItems.value.some(item => item.value === form.value.resolution)) {
    form.value.resolution = '300'
  }
  nativePDF.value = false
  adfFormats.value = []
  form.value.source = ''
  form.value.pages = 1
}

// 把设备选项响应应用到表单；/api/scan/options 与首屏 bootstrap 共用同一套逻辑。
function applyScanOptions(device, opts = {}) {
  adfFormats.value = opts.format?.adfValues || []
  nativePDF.value = opts.format?.type === 'list' &&
    !!opts.format.values?.some(v => v.trim().toLowerCase() === 'pdf')
  if (opts.source?.type === 'list' && opts.source.values?.length) {
    deviceSources.value = opts.source.values
    form.value.source = opts.source.values.includes(opts.source.default)
      ? opts.source.default : opts.source.values[0]
  }
  // 分辨率用设备上报档位(issue #114):list 型直接用枚举值,range 型取
  // min/default/常用值/max 生成;拿不到或解析失败时回落默认档位。
  const ro = opts.resolution
  if (ro && ro.type === 'list' && ro.values?.length) {
    deviceResolutionItems.value = ro.values.map((v) => ({
      value: v,
      isDefault: v === ro.default
    }))
  } else if (ro && ro.type === 'range') {
    const min = Number(ro.min)
    const max = Number(ro.max)
    const def = Number(ro.default)
    if (Number.isFinite(min) && Number.isFinite(max) && max > min) {
      const picks = [...new Set(
        [min, def, 150, 300, 600, max].filter((v) => Number.isFinite(v) && v >= min && v <= max)
      )].sort((a, b) => a - b)
      deviceResolutionItems.value = picks.map((v) => ({
        value: String(v),
        isDefault: v === def
      }))
    }
  } else {
    deviceResolutionItems.value = null
  }
  // 换设备后当前选中值可能不在新档位里,回落到设备默认或首项;自定义选择不受影响
  const values = (deviceResolutionItems.value || DEFAULT_RESOLUTION_ITEMS.value).map((i) => i.value)
  if (form.value.resolution !== 'custom' && !values.includes(form.value.resolution)) {
    form.value.resolution = (ro && values.includes(String(ro.default))) ? String(ro.default) : values[0]
  }
  // 模式下拉按设备能力生成(issue #165):只列出设备真正支持的值,
  // 当前选中值失效时回落到设备默认值,没有默认值就取第一项。
  const mo = opts.mode
  deviceModeValues.value = mo?.type === 'list' && mo.values?.length ? mo.values : null
  const modeValues = modeItems.value.map((item) => item.value)
  if (!modeValues.includes(form.value.mode)) {
    form.value.mode = (mo?.default && modeValues.includes(mo.default)) ? mo.default : modeValues[0]
  }
  // 亮度/对比度只在设备上报可用范围时显示;没上报时请求里也不带这两个字段。
  advancedOptions.value = {
    brightness: parseLevelOption(opts.brightness),
    contrast: parseLevelOption(opts.contrast)
  }
  for (const key of ['brightness', 'contrast']) {
    const option = advancedOptions.value[key]
    form.value[key] = option ? option.default : null
  }
  applyRememberedScanSettings(device)
}

// 直接用已随首屏返回的选项刷新表单（不会再发 /api/scan/options）。
function applyLoadedScanOptions(device, opts) {
  const request = ++optionsRequest
  resetDeviceOptions()
  loadingOptions.value = !!device
  if (device) applyScanOptions(device, opts || {})
  if (request === optionsRequest) loadingOptions.value = false
}

async function loadOptions(device) {
  const request = ++optionsRequest
  resetDeviceOptions()
  loadingOptions.value = !!device
  if (!device) return
  try {
    const resp = await apiFetch(`/api/scan/options?device=${encodeURIComponent(device)}`, {}, () => emit('logout'))
    if (!resp.ok) return
    const data = await resp.json()
    if (request !== optionsRequest) return
    applyScanOptions(device, data.options || {})
  } catch (e) {
    // 获取失败时保留默认选项。
  } finally {
    if (request === optionsRequest) loadingOptions.value = false
  }
}

async function loadRecords() {
  loadingRecords.value = true
  try {
    const resp = await apiFetch('/api/scan/records', {}, () => emit('logout'))
    if (!resp.ok) throw new Error(await readError(resp))
    const data = await resp.json()
    records.value = data.records || []
  } catch (e) {
    toast.add({ title: t('ui.could_not_load_records'), description: e.message, color: 'error', icon: 'i-lucide-x-circle' })
  } finally {
    loadingRecords.value = false
  }
}

async function startScan() {
  if (starting.value || loadingOptions.value || scanActive.value) return
  const pages = needsPageCount.value ? form.value.pages : 1
  if (!Number.isInteger(pages) || pages < 1 || pages > 50) {
    toast.add({ title: t('ui.scan_pages_invalid'), color: 'warning' })
    return
  }
  if (!form.value.device) { toast.add({ title: t('ui.select_a_device'), color: 'warning' }); return }
  // 自定义 dpi:与后端 parseResolution 相同区间校验,非法时阻止提交(issue #114)
  let resolution = form.value.resolution
  if (resolution === 'custom') {
    const n = parseInt(customResolution.value, 10)
    if (!Number.isFinite(n) || n < 50 || n > 4800) {
      toast.add({ title: t('ui.invalid_custom_resolution'), description: t('ui.enter_a_whole_number_from_50_to_4800'), color: 'warning' })
      return
    }
    resolution = String(n)
  }
  starting.value = true
  try {
    // 记住的是这次提交的表单值;请求期间换设备或改表单也不会写到别的设备上。
    const submitted = {
      device: form.value.device,
      mode: form.value.mode,
      resolution,
      source: form.value.source,
      format: form.value.format,
      manualPages: !!form.value.manualPages,
      brightness: form.value.brightness,
      contrast: form.value.contrast
    }
    const payload = {
      device: submitted.device,
      mode: submitted.mode,
      resolution: submitted.resolution,
      source: submitted.source,
      pages,
      format: submitted.format,
      manual: submitted.format === 'pdf' && submitted.manualPages && !sourceIsAdf.value,
      filename: form.value.filename
    }
    // 亮度/对比度与设备默认值相同时不传,由设备保持默认;不然带整数。
    const brightness = levelPayload('brightness')
    if (brightness !== undefined) payload.brightness = brightness
    const contrast = levelPayload('contrast')
    if (contrast !== undefined) payload.contrast = contrast
    const resp = await apiFetch('/api/scan/jobs', {
      method: 'POST',
      body: JSON.stringify(payload)
    }, () => emit('logout'))
    if (!resp.ok) {
      const msg = await readError(resp)
      if (resp.status === 409) throw new Error(t('ui.scan_device_busy'))
      throw new Error(msg)
    }
    // 只有服务端接受任务(HTTP 202)才记住这次设置。
    if (resp.status === 202) {
      const { device: scanDevice, ...settings } = submitted
      rememberScanSettings(scanDevice, settings)
    }
    const data = await resp.json()
    // 立即建立本地占位视图,轮询会补齐真正的 status / log。
    currentJob.value = {
      id: data.jobId,
      device: form.value.device,
      mode: form.value.mode,
      resolution: parseInt(resolution, 10),
      format: form.value.format,
      filename: data.filename,
      status: 'running',
      log: '',
      error: '',
      sizeBytes: 0,
      pagesDone: 0,
      pagesTotal: 0,
      manualPages: !!data.manual,
      token: data.token || '',
      pageCount: 0
    }
    localStorage.setItem(ACTIVE_SCAN_JOB_KEY, data.jobId)
    pollJob(data.jobId)
    toast.add({ title: t('ui.scan_started'), color: 'success', icon: 'i-lucide-check-circle' })
  } catch (e) {
    toast.add({ title: t('ui.scan_failed'), description: e.message, color: 'error', icon: 'i-lucide-x-circle' })
  } finally {
    starting.value = false
  }
}

function pollJob(jobId) {
  clearTimer()
  const tick = async () => {
    try {
      const resp = await apiFetch(`/api/scan/jobs/${jobId}`, {}, () => emit('logout'))
      if (resp.ok) {
        const view = await resp.json()
        if (currentJob.value?.id !== jobId) return
        currentJob.value = view
        if (view.status === 'awaiting_page' && view.pageCount !== prevPageCount) previewTick.value++
        prevPageCount = view.pageCount
        // 只有终态才停轮询;awaiting_page / finalizing 都要继续。
        const active = isActiveScan(view.status)
        if (!active) {
          clearTimer()
          localStorage.removeItem(ACTIVE_SCAN_JOB_KEY)
          await loadRecords()
          return
        }
      } else if (resp.status === 404) {
        currentJob.value = null
        clearTimer()
        localStorage.removeItem(ACTIVE_SCAN_JOB_KEY)
        return
      }
    } catch (e) {
      // 网络抖动,不停止轮询
    }
    pollTimer = setTimeout(tick, 1500)
  }
  pollTimer = setTimeout(tick, 500)
}

let prevPageCount = 0

// 发逐页确认指令(next/rescan/finish)。
async function sendContinue(action) {
  if (currentJob.value?.status !== 'awaiting_page' || confirming.value) return
  confirming.value = true
  try {
    const resp = await apiFetch(`/api/scan/jobs/${currentJob.value.id}/continue`, {
      method: 'POST',
      body: JSON.stringify({ action, token: currentJob.value.token })
    }, () => emit('logout'))
    if (!resp.ok) throw new Error(await readError(resp))
    const view = await resp.json()
    currentJob.value = view
    if (action === 'rescan') previewTick.value++
  } catch (e) {
    toast.add({ title: t('ui.scan_failed'), description: e.message, color: 'error', icon: 'i-lucide-x-circle' })
  } finally {
    confirming.value = false
  }
}

function clearTimer() {
  if (pollTimer) {
    clearTimeout(pollTimer)
    pollTimer = null
  }
}

async function cancelCurrentJob() {
  if (!currentJob.value) return
  try {
    const resp = await apiFetch(`/api/scan/jobs/${currentJob.value.id}`, { method: 'DELETE' }, () => emit('logout'))
    if (!resp.ok) throw new Error(await readError(resp))
    toast.add({ title: t('ui.cancellation_requested'), color: 'warning' })
  } catch (e) {
    toast.add({ title: t('ui.could_not_cancel'), description: e.message, color: 'error' })
  }
}

// 历史预览:文件要带登录态取成 blob,不能直接把接口地址塞给 <img src>。
const previewOpen = ref(false)
const previewRecord = ref(null)
const previewUrl = ref('')
const previewType = ref('')
const previewLoading = ref(false)
const previewError = ref('')
let previewRequest = 0

function releasePreviewUrl() {
  if (!previewUrl.value) return
  try { URL.revokeObjectURL(previewUrl.value) } catch (e) { /* 已经释放过 */ }
  previewUrl.value = ''
}

function closePreview() {
  previewOpen.value = false
}

async function openPreview(rec) {
  releasePreviewUrl()
  previewRecord.value = rec
  previewType.value = String(rec.format || '').toLowerCase() === 'pdf' ? 'pdf' : 'image'
  previewError.value = ''
  previewLoading.value = true
  previewOpen.value = true
  const request = ++previewRequest
  try {
    const resp = await apiFetch(`/api/scan/records/${rec.id}/file`, {}, () => emit('logout'))
    if (!resp.ok) throw new Error(await readError(resp))
    const blob = await resp.blob()
    if (request !== previewRequest || !previewOpen.value) return
    if (blob.type === 'application/pdf') previewType.value = 'pdf'
    previewUrl.value = URL.createObjectURL(blob)
  } catch (e) {
    if (request !== previewRequest) return
    previewError.value = e.message || t('ui.scan_preview_failed')
  } finally {
    if (request === previewRequest) previewLoading.value = false
  }
}

// 点遮罩或按 Esc 关闭时也要清掉 blob URL。
watch(previewOpen, (open) => {
  if (open) return
  previewRequest++
  previewLoading.value = false
  previewError.value = ''
  previewRecord.value = null
  releasePreviewUrl()
})

async function download(rec) {
  // 下载走 <a>,而不是 fetch,方便浏览器直接触发保存对话框。
  const a = document.createElement('a')
  a.href = `/api/scan/records/${rec.id}/file`
  a.rel = 'noopener'
  document.body.appendChild(a)
  a.click()
  a.remove()
}

async function confirmDelete(rec) {
  if (!confirm(t('ui.delete_scan_the_file_and_record_will_be_permanently_removed', { p0: rec.filename }))) return
  try {
    const resp = await apiFetch(`/api/scan/records/${rec.id}`, { method: 'DELETE' }, () => emit('logout'))
    if (!resp.ok) throw new Error(await readError(resp))
    toast.add({ title: t('ui.deleted'), color: 'success', icon: 'i-lucide-check-circle' })
    await loadRecords()
  } catch (e) {
    toast.add({ title: t('ui.could_not_delete'), description: e.message, color: 'error', icon: 'i-lucide-x-circle' })
  }
}

// 设备切换时刷新参数（可能改变可用的 source / mode / 亮度对比度）。
watch(() => form.value.device, (dev) => {
  if (suppressDeviceOptionsLoad) return
  loadOptions(dev)
}, { flush: 'sync' })

// 首屏一次请求拿齐设备清单、扫描记录、默认设备选项与待续接任务，
// 替代 /api/scan/devices、/api/scan/records、/api/scan/options 与 /api/scan/jobs/{id}。
async function loadBootstrap() {
  const saved = localStorage.getItem(ACTIVE_SCAN_JOB_KEY)
  const url = saved
    ? `/api/scan/bootstrap?resume=${encodeURIComponent(saved)}`
    : '/api/scan/bootstrap'
  const deviceRequest = ++devicesRequestSeq
  loadingDevices.value = true
  loadingRecords.value = true
  try {
    const resp = await apiFetch(url, {}, () => emit('logout'))
    if (!resp.ok) throw new Error(await readError(resp))
    const data = await resp.json()
    records.value = data.records || []
    if (deviceRequest === devicesRequestSeq) {
      const list = data.devices || []
      // applyScanDevices 可能默认选中第一台设备；用标记跳过 watch，
      // 避免它再去请求一次已经随 bootstrap 返回的 options。
      suppressDeviceOptionsLoad = true
      try {
        applyScanDevices(list)
      } finally {
        suppressDeviceOptionsLoad = false
      }
      const selected = form.value.device
      // 后端按同一套可用性规则（#173）选了默认设备并带回它的 options，
      // 只有当前选中的就是这台时才直接应用；否则照常单独拉取。
      if (selected && selected === defaultScanDeviceName(list) && data.options) {
        applyLoadedScanOptions(selected, data.options)
      } else {
        // 没有设备时只会清空选项状态；已选设备不是默认设备时照常单独拉取。
        await loadOptions(selected)
      }
    }
    if (saved) {
      // 刷新恢复:续接上次未结束的扫描任务(逐页确认等待期会持续较久)。
      const view = data.activeJob
      if (view && isActiveScan(view.status)) {
        currentJob.value = view
        prevPageCount = view.pageCount || 0
        pollJob(saved)
        toast.add({ title: t('ui.scan_resumed'), color: 'info' })
      } else {
        localStorage.removeItem(ACTIVE_SCAN_JOB_KEY)
      }
    }
  } finally {
    if (deviceRequest === devicesRequestSeq) loadingDevices.value = false
    loadingRecords.value = false
  }
}

onMounted(async () => {
  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', handleVisibilityChange)
  }
  startDevicePolling()
  try {
    await loadBootstrap()
  } catch (e) {
    toast.add({ title: t('ui.could_not_load_devices'), description: e.message, color: 'error', icon: 'i-lucide-x-circle' })
  }
})
onBeforeUnmount(() => {
  clearTimer()
  stopDevicePolling()
  if (typeof document !== 'undefined') {
    document.removeEventListener('visibilitychange', handleVisibilityChange)
  }
  releasePreviewUrl()
})
</script>
