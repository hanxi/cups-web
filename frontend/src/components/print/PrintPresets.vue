<template>
  <div>
    <UDropdownMenu :items="menuItems" :content="{ align: 'end' }" @update:open="onMenuOpenChange">
      <UButton variant="ghost" color="neutral" size="xs" icon="i-lucide-bookmark" trailing-icon="i-lucide-chevron-down" :loading="loading">
        {{ presetsButtonLabel }}
      </UButton>
    </UDropdownMenu>

    <!-- 保存为预置 -->
    <UModal :title="t('ui.save_current_settings_as_preset')" v-model:open="showSave">
      <template #content>
        <div class="p-6 space-y-4">
          <h3 class="text-lg font-semibold flex items-center gap-2">
            <UIcon name="i-lucide-bookmark-plus" class="w-5 h-5 text-primary" /> {{ t('ui.save_current_settings_as_preset') }} </h3>
          <UFormField :label="t('ui.preset_name')" :hint="sameNamePreset ? t('ui.a_preset_with_this_name_exists_saving_will_overwrite_it') : undefined">
            <UInput v-model="saveName" :placeholder="t('ui.for_example_black_and_white_double_sided')" maxlength="64" class="w-full" autofocus @keydown.enter="savePreset" />
          </UFormField>
          <div class="flex justify-end gap-2 pt-2">
            <UButton variant="ghost" @click="showSave = false">{{ t('ui.cancel') }}</UButton>
            <UButton color="primary" :loading="saving" :disabled="!saveName.trim()" @click="savePreset">
              {{ sameNamePreset ? t('ui.overwrite') : t('ui.save') }}
            </UButton>
          </div>
        </div>
      </template>
    </UModal>

    <!-- 管理预置 -->
    <UModal :title="t('ui.manage_presets')" v-model:open="showManage">
      <template #content>
        <div class="p-6 space-y-4">
          <h3 class="text-lg font-semibold flex items-center gap-2">
            <UIcon name="i-lucide-bookmark" class="w-5 h-5 text-primary" /> {{ t('ui.manage_presets') }} </h3>
          <div v-if="canSetDefault" class="space-y-2 text-sm">
            <p class="text-muted">{{ t('ui.shared_print_default_help') }}</p>
            <p class="text-muted">
              {{ defaultPreset ? t('ui.shared_print_default_current', { name: defaultPreset.name }) : t('ui.shared_print_default_none') }}
            </p>
          </div>
          <p v-if="presets.length === 0" class="text-sm text-muted">{{ t('ui.no_saved_presets') }}</p>
          <ul v-else class="divide-y divide-default border border-default rounded-lg">
            <li v-for="p in presets" :key="p.id" class="flex items-center gap-2 p-2">
              <UInput v-if="renamingId === p.id" v-model="renameValue" maxlength="64" size="sm" class="flex-1" autofocus
                @keydown.enter="renamePreset(p)" @keydown.esc="renamingId = 0" />
              <span v-else class="flex-1 text-sm truncate" :title="p.name">{{ p.name }}</span>
              <UBadge v-if="canManage && p.isDefault" color="primary" variant="subtle" size="xs">{{ t('ui.my_print_default') }}</UBadge>
              <template v-if="renamingId === p.id">
                <UButton size="xs" color="primary" icon="i-lucide-check" :aria-label="t('ui.save')" :loading="busyId === p.id" :disabled="!renameValue.trim()" @click="renamePreset(p)" />
                <UButton size="xs" variant="ghost" icon="i-lucide-x" :aria-label="t('ui.cancel')" @click="renamingId = 0" />
              </template>
              <template v-else>
                <div v-if="canManage || canSetDefault" class="flex items-center gap-3 mr-1">
                  <UButton v-if="canManage && !p.isDefault" size="xs" variant="ghost" icon="i-lucide-star"
                    :title="t('ui.set_my_print_default')" :aria-label="t('ui.set_my_print_default')"
                    :disabled="savingDefault || savingMyDefault || busyId !== 0" @click="setMyDefault(p, true)" />
                  <UButton v-else-if="canManage && p.isDefault" size="xs" variant="ghost" icon="i-lucide-star-off"
                    :title="t('ui.clear_my_print_default')" :aria-label="t('ui.clear_my_print_default')"
                    :disabled="savingDefault || savingMyDefault || busyId !== 0" @click="setMyDefault(p, false)" />
                  <UButton v-if="canSetDefault && defaultPreset?.id !== p.id" size="xs" variant="ghost" icon="i-lucide-globe"
                    :title="t('ui.set_shared_print_default')" :aria-label="t('ui.set_shared_print_default')"
                    :disabled="savingDefault || savingMyDefault || busyId !== 0" @click="setDefault(p.id)" />
                  <UButton v-else-if="canSetDefault" size="xs" variant="ghost" icon="i-lucide-globe-off"
                    :title="t('ui.clear_shared_print_default')" :aria-label="t('ui.clear_shared_print_default')"
                    :disabled="savingDefault || savingMyDefault || busyId !== 0" @click="setDefault(0)" />
                </div>
                <UButton size="xs" variant="ghost" icon="i-lucide-pencil" :title="t('ui.rename_preset')" :aria-label="t('ui.rename_preset')" :disabled="savingDefault || savingMyDefault || busyId !== 0" @click="startRename(p)" />
                <UButton size="xs" variant="ghost" icon="i-lucide-save" :title="t('ui.update_preset_with_current_settings')" :aria-label="t('ui.update_preset_with_current_settings')" :loading="busyId === p.id" :disabled="savingDefault || savingMyDefault || busyId !== 0" @click="overwritePreset(p)" />
                <UButton size="xs" variant="ghost" color="error" icon="i-lucide-trash-2" :title="t('ui.delete')" :aria-label="t('ui.delete')" :disabled="savingDefault || savingMyDefault || busyId !== 0" @click="deletePreset(p)" />
              </template>
            </li>
          </ul>
          <div class="flex justify-end pt-2">
            <UButton variant="ghost" @click="showManage = false">{{ t('ui.close') }}</UButton>
          </div>
        </div>
      </template>
    </UModal>
  </div>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import { ref, computed, onMounted, watch } from 'vue'
import { apiFetch, readError } from '../../utils/api'
import { samePrintSettings } from '../../utils/print-settings.js'

// 打印预置入口（issue #128）：命名预置存服务端，按用户隔离。
// guest 是多人共享账号，只能恢复打印页默认设置。
const { t } = useI18n()
const toast = useToast()

const props = defineProps({
  canManage: { type: Boolean, default: false },
  canSetDefault: { type: Boolean, default: false },
  defaultPreset: { type: Object, default: null },
  // 父组件首屏聚合拿到的初始预置列表。传入（含空数组）时跳过首次请求，
  // 之后的增删改仍走原接口刷新；不传（null）时保持独立加载。
  initialPresets: { type: Array, default: null },
  // 返回当前表单的打印参数快照（含水印文字）
  snapshot: { type: Function, required: true }
})
const emit = defineEmits(['apply', 'reset', 'refresh-default', 'refresh-my-default', 'update-default', 'logout'])

const presets = ref(Array.isArray(props.initialPresets) ? [...props.initialPresets] : [])
const loading = ref(false)
const showSave = ref(false)
const saveName = ref('')
const saving = ref(false)
const showManage = ref(false)
const renamingId = ref(0)
const renameValue = ref('')
const busyId = ref(0)
const savingDefault = ref(false)
const savingMyDefault = ref(false)
const matchedPresetName = ref('')

const presetsButtonLabel = computed(() => matchedPresetName.value
  ? t('ui.print_presets_with_name', { name: matchedPresetName.value })
  : t('ui.print_presets'))

// snapshot() 读取的是打印页的响应式表单值；参数或预置列表变化时只触发一次，
// 不在每次渲染时比较。打开菜单时也会再刷新一次当前预置名。
watch(
  [() => JSON.stringify(props.snapshot?.() ?? null), () => presets.value],
  () => { matchedPresetName.value = matchingPresetName() },
  { immediate: true }
)

// 首屏聚合结果晚于组件挂载到达时同步到列表。
watch(() => props.initialPresets, (list) => {
  if (Array.isArray(list)) presets.value = [...list]
})

const sameNamePreset = computed(() => {
  const name = saveName.value.trim()
  return name ? presets.value.find(p => p.name === name) : null
})

const menuItems = computed(() => {
  const groups = []
  if (props.canManage) {
    groups.push(presets.value.length
      ? presets.value.map(p => ({ label: p.name, icon: 'i-lucide-bookmark-check', onSelect: () => applyPreset(p) }))
      : [{ label: t('ui.no_saved_presets'), disabled: true }])
    const actions = [{ label: t('ui.save_current_settings_as_preset'), icon: 'i-lucide-bookmark-plus', onSelect: openSave }]
    if (presets.value.length || props.canSetDefault) actions.push({ label: t('ui.manage_presets'), icon: 'i-lucide-list', onSelect: openManage })
    groups.push(actions)
  }
  groups.push([{ label: t('ui.restore_default_settings'), icon: 'i-lucide-rotate-ccw', onSelect: restoreDefaults }])
  return groups
})

async function request(url, options, failureTitle) {
  try {
    const resp = await apiFetch(url, options, () => emit('logout'))
    if (!resp.ok) {
      if (resp.status !== 401) toast.add({ title: failureTitle, description: await readError(resp), color: 'error', icon: 'i-lucide-x-circle' })
      return null
    }
    return await resp.json()
  } catch (e) {
    toast.add({ title: failureTitle, description: e.message, color: 'error', icon: 'i-lucide-x-circle' })
    return null
  }
}

async function loadPresets() {
  if (!props.canManage) return
  loading.value = true
  const list = await request('/api/print-presets', {}, t('ui.could_not_load_print_presets'))
  if (list) presets.value = list
  loading.value = false
}

function jsonBody(method, body) {
  return { method, body: JSON.stringify(body) }
}

function matchingPresetName() {
  const current = props.snapshot()
  return presets.value.find(p => samePrintSettings(current, p.settings))?.name ?? ''
}

// 下拉菜单打开时比较一次当前表单参数，避免每次渲染都做多组快照对比。
function onMenuOpenChange(open) {
  if (!open) return
  matchedPresetName.value = matchingPresetName()
}

function applyPreset(p) {
  emit('apply', p.settings)
  toast.add({ title: t('ui.preset_applied', { p0: p.name }), color: 'success', icon: 'i-lucide-check-circle' })
}

function restoreDefaults() {
  emit('reset')
  toast.add({ title: t('ui.default_settings_restored'), color: 'success', icon: 'i-lucide-check-circle' })
}

function openSave() {
  saveName.value = ''
  showSave.value = true
}

function openManage() {
  renamingId.value = 0
  showManage.value = true
  refreshDefaults()
}

async function setDefault(presetId) {
  if (savingDefault.value || savingMyDefault.value || busyId.value) return
  savingDefault.value = true
  const result = await request('/api/admin/print-default', jsonBody('PUT', { presetId }), t('ui.could_not_save_shared_print_default'))
  savingDefault.value = false
  if (result) emit('update-default', result.preset)
}

async function setMyDefault(preset, value) {
  if (savingMyDefault.value || savingDefault.value || busyId.value) return
  savingMyDefault.value = true
  const result = await request(`/api/print-presets/${preset.id}/default`, jsonBody('PUT', { value }), t('ui.could_not_save_my_print_default'))
  savingMyDefault.value = false
  if (!result) return
  await loadPresets()
  emit('refresh-my-default')
}

function refreshDefaults() {
  if (props.canSetDefault) emit('refresh-default')
  emit('refresh-my-default')
}

async function savePreset() {
  const name = saveName.value.trim()
  if (!name || saving.value) return
  saving.value = true
  const existing = sameNamePreset.value
  const settings = props.snapshot()
  const saved = existing
    ? await request(`/api/print-presets/${existing.id}`, jsonBody('PUT', { settings }), t('ui.could_not_save_print_preset'))
    : await request('/api/print-presets', jsonBody('POST', { name, settings }), t('ui.could_not_save_print_preset'))
  saving.value = false
  if (!saved) return
  showSave.value = false
  toast.add({ title: t('ui.preset_saved', { p0: saved.name }), color: 'success', icon: 'i-lucide-check-circle' })
  if (existing) refreshDefaults()
  await loadPresets()
}

function startRename(p) {
  renamingId.value = p.id
  renameValue.value = p.name
}

async function renamePreset(p) {
  const name = renameValue.value.trim()
  if (!name || busyId.value) return
  if (name === p.name) { renamingId.value = 0; return }
  busyId.value = p.id
  const saved = await request(`/api/print-presets/${p.id}`, jsonBody('PUT', { name }), t('ui.could_not_save_print_preset'))
  busyId.value = 0
  if (!saved) return
  renamingId.value = 0
  refreshDefaults()
  await loadPresets()
}

async function overwritePreset(p) {
  if (busyId.value) return
  busyId.value = p.id
  const saved = await request(`/api/print-presets/${p.id}`, jsonBody('PUT', { settings: props.snapshot() }), t('ui.could_not_save_print_preset'))
  busyId.value = 0
  if (!saved) return
  toast.add({ title: t('ui.preset_saved', { p0: saved.name }), color: 'success', icon: 'i-lucide-check-circle' })
  refreshDefaults()
  await loadPresets()
}

async function deletePreset(p) {
  if (busyId.value || !confirm(t('ui.delete_print_preset_confirm', { p0: p.name }))) return
  busyId.value = p.id
  const ok = await request(`/api/print-presets/${p.id}`, { method: 'DELETE' }, t('ui.could_not_delete_print_preset'))
  busyId.value = 0
  if (ok) {
    refreshDefaults()
    await loadPresets()
  }
}

onMounted(() => {
  if (!Array.isArray(props.initialPresets)) loadPresets()
})
</script>
