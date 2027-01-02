<template>
  <UCard>
    <template #header>
      <div class="flex flex-wrap items-center gap-3">
        <h2 class="text-lg font-semibold">{{ t(`queue.${section}`) }}</h2>
        <span class="ms-auto text-sm text-muted">{{ checked }}</span>
        <UButton icon="i-lucide-refresh-cw" variant="outline" :loading="loading" :disabled="busy" @click="refresh">
          {{ t('queue.refresh') }}
        </UButton>
      </div>
    </template>
    <div class="space-y-4">
      <UProgress v-if="loading" size="xs" />
      <UAlert v-if="error" color="error" :title="error" />
      <UAlert v-if="!devices && checked && queues.some(isUSB)" color="warning" :title="t('queue.scanFailed')" />
      <template v-if="section === 'backup'">
        <p class="text-sm text-muted">{{ t('queue.backupHint') }}</p>
        <div class="flex flex-wrap items-center gap-3">
          <UButton :disabled="!queues.length" icon="i-lucide-download" @click="download">{{ t('queue.export') }}</UButton>
          <label>{{ t('queue.import') }} <input type="file" accept=".json" @change="upload" /></label>
        </div>
        <div v-for="q in imported" :key="q.name" class="flex flex-wrap items-center gap-3 border-t border-default pt-3">
          <div class="min-w-0 break-all">
            <b>{{ q.name }}</b> · {{ q.makeAndModel }} · {{ q.location }}
            <p>{{ q.device || t('queue.hidden') }}</p>
          </div>
          <UButton variant="outline" class="ms-auto" :disabled="!q.device || loading || busy" @click="restore(q)">{{ t('queue.restore') }}</UButton>
        </div>
      </template>
      <template v-else>
        <div v-if="affected.length && section !== 'drivers'" class="flex flex-wrap items-center gap-3 rounded-lg bg-warning/10 p-4">
          <UIcon name="i-lucide-triangle-alert" class="size-5 text-warning" />
          <span>{{ t('queue.check', { count: affected.length }) }}</span>
          <UButton class="ms-auto" color="warning" variant="outline" :disabled="loading || busy" @click="bind(affected)">{{ t('queue.batch') }}</UButton>
        </div>
        <template v-if="section === 'usb'">
          <div v-for="(ports, hub) in topology" :key="hub">
            <b dir="ltr">USB · {{ hub }}</b>
            <div v-for="d in ports" :key="d" class="ms-2 flex flex-wrap items-center gap-3 border-s-2 border-default p-3">
              <UBadge color="neutral" dir="ltr">{{ usbPort(d) || 'USB' }}</UBadge>
              <code class="min-w-0 flex-1 break-all text-xs" dir="ltr">{{ usbBase(d) }}</code>
              <UButton v-if="owner(d)" variant="soft" @click="open(owner(d))">{{ owner(d).name }}</UButton>
              <UButton v-else variant="outline" @click="emit('add')">{{ t('ui.add_printer') }}</UButton>
            </div>
          </div>
          <p v-if="!devices?.length" class="text-muted">{{ t('queue.noUSB') }}</p>
        </template>
        <div v-if="section === 'queues'" class="flex flex-wrap gap-2">
          <UButton v-for="key in ['all','checkFilter','paused']" :key="key" size="sm" color="neutral"
            :variant="filter === key ? 'soft' : 'ghost'" @click="filter = key">
            {{ t(`queue.${key}`) }} · {{ groups[key].length }}
          </UButton>
        </div>
        <p v-if="!rows.length && !loading && section !== 'usb'" class="text-muted">{{ t('queue.empty') }}</p>
        <div v-for="q in rows" :key="q.name" class="grid items-center gap-3 border-t border-default pt-4 sm:grid-cols-2 lg:grid-cols-[2fr_1fr_1fr_1fr_auto]">
          <div class="flex min-w-0 items-center gap-3">
            <UIcon name="i-lucide-printer" class="size-6 shrink-0 text-muted" />
            <div class="break-all">
              <b>{{ q.name }}</b>
              <UBadge v-if="q.default" class="ms-2" variant="subtle">{{ t('queue.isDefault') }}</UBadge>
              <p class="text-sm text-muted">{{ [q.info, q.location, q.shared && t('queue.sharing')].filter(Boolean).join(' · ') }}</p>
              <p class="text-xs text-muted">{{ q.makeAndModel }}</p>
            </div>
          </div>
          <div>
            <UBadge v-if="isUSB(q)" :color="status(q) === 'online' ? 'success' : status(q) === 'unknown' ? 'neutral' : 'warning'" variant="subtle">
              {{ t(`queue.${status(q)}`) }}
            </UBadge>
            <p dir="ltr" class="break-all text-sm text-muted">{{ q.port || q.device || '—' }}</p>
          </div>
          <div>
            <span>{{ t(`queue.${q.state || 'unknown'}`) }}</span>
            <p class="break-all text-xs text-warning">{{ q.reasons?.join(', ') }}</p>
          </div>
          <div>
            {{ t('queue.jobs', { count: q.jobs ?? '—' }) }}
            <p class="text-sm text-muted">{{ t(q.accepting == null ? 'queue.unknown' : q.accepting ? 'queue.accepting' : 'queue.rejecting') }}</p>
          </div>
          <div class="flex flex-wrap gap-2">
            <UButton v-if="section === 'drivers'" variant="outline" @click="open(q,'edit')">{{ t('queue.edit') }}</UButton>
            <UButton v-else-if="affected.includes(q)" variant="outline" @click="bind([q])">{{ t('queue.bind') }}</UButton>
            <UButton v-else variant="outline" @click="open(q,q.state === 'paused' ? 'resume' : 'test')">
              {{ t(q.state === 'paused' ? 'queue.resume' : 'queue.test') }}
            </UButton>
            <UButton color="neutral" variant="outline" @click="open(q)">{{ t('queue.manage') }}</UButton>
          </div>
        </div>
      </template>
      <p v-for="result in results" :key="result.name" :class="result.error ? 'text-error' : 'text-success'">
        {{ result.name }} · {{ result.error || t('queue.done') }}
      </p>
    </div>
  </UCard>
  <UModal v-model:open="shown" :dismissible="!busy" :close="busy ? false : undefined" :title="swapReview ? t('queue.swap') : t(`queue.${action}`)">
    <template #body>
      <div class="space-y-4">
        <template v-if="swapReview">
          <div v-for="q in [current, peer]" :key="q.name" class="grid gap-2 rounded-lg border border-default p-3 sm:grid-cols-2 sm:items-center">
            <div class="min-w-0 break-all">
              <b>{{ q.name }}</b>
              <p class="text-sm text-muted">{{ t('queue.online') }} · {{ t('queue.jobs', { count: q.jobs ?? '—' }) }}</p>
            </div>
            <div class="flex items-center gap-2" dir="ltr">
              <span class="text-muted">{{ q.port }}</span>
              <UIcon name="i-lucide-arrow-right" />
              <UBadge>{{ q === current ? peer.port : current.port }}</UBadge>
            </div>
          </div>
          <UAlert color="warning" icon="i-lucide-triangle-alert" :title="t('queue.swapPause')" :description="t('queue.swapCheck')" />
          <p class="text-sm text-muted">{{ t('queue.swapKeep') }}</p>
        </template>
        <template v-else-if="action === 'bind'">
          <p>{{ t(batch ? 'queue.batchHint' : 'queue.bindHint') }}</p>
          <div v-for="q in selected" :key="q.name" class="space-y-1">
            <b>{{ q.name }}</b> · {{ q.location }} · {{ t('queue.jobs', { count: q.jobs ?? '—' }) }}
            <p class="break-all text-xs text-muted" dir="ltr">{{ q.device }}</p>
            <UBadge v-if="!review && q.port" color="neutral" dir="ltr">{{ q.port }}</UBadge>
            <select v-if="!review" v-model="targets[q.name]" class="w-full rounded-md border border-default bg-default p-2" :aria-label="q.name">
              <option value="">{{ t('queue.skip') }}</option>
              <option v-for="{ device, owner, swap } in options[q.name]" :key="device" :value="device" :disabled="!!owner && !swap">
                {{ usbPort(device) }} · {{ owner ? t(swap ? 'queue.swapWith' : 'queue.occupiedBy', { name: owner.name }) : t('queue.freePort') }}
              </option>
            </select>
            <p v-else>{{ q.port }} → {{ usbPort(targets[q.name]) || t('queue.skip') }}</p>
            <p v-if="!options[q.name].length" class="text-warning">{{ t('queue.noMatch') }}</p>
          </div>
          <UAlert v-if="duplicate" color="error" :title="t('queue.duplicate')" />
        </template>
        <template v-else>
          <b>{{ current.name }}</b> · {{ current.makeAndModel }}
          <p class="break-all text-sm text-muted" dir="ltr">{{ current.device || t('queue.hidden') }}</p>
          <p>{{ t('queue.jobs', { count: current.jobs ?? '—' }) }} · {{ t('queue.schedules', { count: refsForQueue.schedules }) }}</p>
          <UAlert v-if="refsForQueue.presets && action === 'delete'" color="warning" :title="t('queue.presets', { count: refsForQueue.presets })" />
          <template v-if="action === 'manage'">
            <UButton variant="link" icon="i-lucide-list-todo" @click="showJobs">{{ t('ui.cups_jobs') }}</UButton>
            <div v-if="jobs" class="max-h-40 overflow-auto text-sm">
              <p v-if="!jobs.length">{{ t('ui.no_unfinished_jobs') }}</p>
              <p v-for="job in jobs" :key="job.id" class="break-all">#{{ job.id }} · {{ job.name }} · {{ job.user }}</p>
            </div>
            <div class="flex flex-wrap gap-2">
              <UButton v-for="op in operations" :key="op" variant="outline" :color="op === 'delete' ? 'error' : 'neutral'" @click="open(current,op)">{{ t(`queue.${op}`) }}</UButton>
            </div>
            <UFormField :label="t('queue.address')"><UInput v-model="link" class="w-full" dir="ltr" /></UFormField>
            <UButton variant="soft" @click="copy">{{ t('queue.copy') }}</UButton>
          </template>
          <template v-else-if="action === 'edit' || action === 'restore'">
            <UFormField :label="t('queue.description')"><UInput v-model="form.info" class="w-full" /></UFormField>
            <UFormField :label="t('queue.location')"><UInput v-model="form.location" class="w-full" /></UFormField>
            <UFormField v-if="form.device" :label="t('queue.device')">
              <UInput v-model="form.device" :disabled="isUSB(form)" class="w-full" dir="ltr" />
            </UFormField>
            <UCheckbox v-if="form.shared != null" v-model="form.shared" :label="t('queue.shared')" />
            <UFormField :label="t('queue.driver')" :help="form.makeAndModel">
              <form class="my-2 flex gap-2" @submit.prevent="search">
                <UInput v-model="query" class="flex-1" :placeholder="t('ui.smb_driver')" />
                <UButton type="submit" :disabled="!query.trim()">{{ t('queue.search') }}</UButton>
              </form>
              <select v-model="form.model" class="w-full rounded-md border border-default bg-default p-2" :aria-label="t('queue.driver')">
                <option value="">{{ t(creating ? 'queue.choose' : 'queue.keep') }}</option>
                <option v-if="/^ipps?:/.test(form.device)" value="everywhere">IPP Everywhere</option>
                <option value="raw">Raw</option>
                <option v-for="m in models" :key="m.value" :value="m.value">{{ m.label }}</option>
              </select>
            </UFormField>
            <UCheckbox v-if="action === 'restore' && form.default" v-model="setDefault" :label="t('queue.default')" />
            <UAlert color="warning" :title="t('queue.pauseHint')" />
          </template>
          <UAlert v-else-if="action === 'delete'" color="error" :title="t('queue.deleteHint')" />
          <UCheckbox v-else-if="action === 'test'" v-model="tspl" :label="t('queue.tspl')" />
          <UAlert v-else-if="action === 'resume'" color="warning" :title="t('queue.resumeHint')" />
        </template>
        <UAlert v-if="problem" color="error" :title="problem" />
      </div>
    </template>
    <template #footer>
      <div class="ms-auto flex gap-2">
        <UButton color="neutral" variant="outline" :disabled="busy" @click="review ? review = false : shown = false">{{ t(review ? 'queue.goBack' : 'ui.cancel') }}</UButton>
        <UButton v-if="action !== 'manage'" :disabled="blocked" :loading="busy" :icon="swapReview ? 'i-lucide-arrow-left-right' : undefined" :color="swapReview ? 'warning' : action === 'delete' ? 'error' : 'primary'" @click="submit">
          {{ t(swapReview ? 'queue.swapConfirm' : action === 'bind' && !review ? 'queue.review' : 'queue.confirm') }}
        </UButton>
      </div>
    </template>
  </UModal>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiFetch, readError } from '../utils/api'
import { bindingOptions, bindingOwner, connection, parseSnapshot, snapshot, usbBase, usbPort } from '../utils/queues.js'

const props = defineProps({ section: String })
const emit = defineEmits(['logout', 'add'])
const { t } = useI18n()
const toast = useToast()
const queues = ref([])
const references = ref({})
const devices = ref(null)
const checked = ref('')
const loading = ref(false)
const error = ref('')
const busy = ref(false)
const filter = ref('all')
const results = ref([])
const imported = ref([])
const isUSB = q => q.device.startsWith('usb://')
const status = q => connection(q, devices.value)
const owner = d => bindingOwner(d, queues.value)

const affected = computed(() => queues.value.filter(q => ['missing','ambiguous'].includes(status(q))))
const groups = computed(() => ({ all: queues.value, paused: queues.value.filter(q => q.state === 'paused'), checkFilter: affected.value }))
const rows = computed(() => props.section === 'usb' ? affected.value : props.section === 'drivers' ? queues.value : groups.value[filter.value])
const topology = computed(() => {
  const hubs = {}
  for (const device of devices.value || []) {
    const port = usbPort(device)
    const hub = port.includes('.') ? port.slice(0,port.lastIndexOf('.')) : port.split('-')[0] || '—'
    hubs[hub] ||= []
    hubs[hub].push(device)
  }
  return hubs
})

async function request(path, body) {
  const response = await apiFetch('/api/admin/drivers/manage' + path,
    body ? { method: 'POST', body: JSON.stringify(body) } : {}, () => emit('logout'))
  if (!response.ok) throw Error(await readError(response))
  return response.json()
}

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const [data, counts] = await Promise.all([request('?scan=1'), request('/references')])
    queues.value = data.queues
    devices.value = data.devices
    references.value = counts
    checked.value = new Date().toLocaleTimeString()
  } catch (e) {
    error.value = e.message
    devices.value = null
    queues.value = []
    checked.value = ''
  } finally { loading.value = false }
}
onMounted(refresh)

const shown = ref(false)
const action = ref('manage')
const selected = ref([])
const current = computed(() => selected.value[0] || { name: '', device: '' })
const refsForQueue = computed(() => {
  const key = current.value.name.toLowerCase()
  return Object.hasOwn(references.value, key) ? references.value[key] : { schedules: 0, presets: 0 }
})
const form = ref({})
const targets = ref(Object.create(null))
const review = ref(false)
const batch = ref(false)
const options = computed(() => Object.fromEntries(selected.value.map(q =>
  [q.name, bindingOptions(q, queues.value, devices.value, !batch.value)])))
const peer = computed(() => action.value === 'bind' &&
  options.value[current.value.name]?.find(o => o.swap && o.device === targets.value[current.value.name])?.owner)
const swapReview = computed(() => review.value && !!peer.value)
const problem = ref('')
const tspl = ref(false)
const link = ref('')
const query = ref('')
const models = ref([])
const jobs = ref(null)
const setDefault = ref(false)
const creating = computed(() => action.value === 'restore' && !queues.value.some(q => q.name === current.value.name))
const operations = computed(() => {
  const q = current.value
  return ['edit', ...(isUSB(q) ? ['bind'] : []), q.state === 'paused' ? 'resume' : 'pause',
    q.accepting ? 'reject' : 'accept', 'default', 'test', 'delete']
})
const changes = computed(() => selected.value.filter(q => targets.value[q.name]))
const duplicate = computed(() => new Set(changes.value.map(q => targets.value[q.name])).size !== changes.value.length)
const blocked = computed(() => loading.value || busy.value || !checked.value ||
  (action.value === 'bind' && (duplicate.value || !changes.value.length)) ||
  (creating.value && !form.value.model) ||
  (action.value === 'delete' && (current.value.jobs > 0 || refsForQueue.value.schedules > 0)))

function open(q, op = 'manage') {
  if (loading.value || busy.value) return
  batch.value = false
  action.value = op
  selected.value = [q]
  targets.value = Object.create(null)
  targets.value[q.name] = ''
  form.value = { ...q, model: '' }
  review.value = tspl.value = setDefault.value = false
  jobs.value = null
  models.value = []
  query.value = problem.value = ''
  link.value = 'ipp://' + window.location.hostname + ':631/printers/' + encodeURIComponent(q.name)
  shown.value = true
}

function bind(list) {
  open(list[0], 'bind')
  batch.value = true
  selected.value = list
  for (const q of list) targets.value[q.name] = ''
}

async function showJobs() {
  const q = current.value
  try {
    const response = await apiFetch('/api/cups-jobs', {}, () => emit('logout'))
    if (!response.ok) throw Error(await readError(response))
    const items = await response.json()
    if (q === current.value) jobs.value = (items || []).filter(job => job.printerName === q.name)
  } catch (e) { problem.value = e.message }
}

async function copy() {
  try {
    await navigator.clipboard.writeText(link.value)
    toast.add({ title: t('queue.done') })
  } catch { problem.value = t('queue.copyHint') }
}

async function search() {
  const edited = form.value
  const term = query.value
  try {
    const items = await request('/models?q=' + encodeURIComponent(term))
    if (edited !== form.value || term !== query.value) return
    models.value = items
    edited.model = ''
    problem.value = items.length ? '' : t('ui.smb_no_model')
  } catch (e) { problem.value = e.message }
}

async function submit() {
  if (blocked.value) return
  if (action.value === 'bind' && !review.value) {
    review.value = true
    return
  }
  busy.value = true
  results.value = []
  problem.value = ''
  const partner = peer.value
  const op = partner ? 'swap' : action.value
  const list = op === 'bind' ? changes.value : selected.value
  const payload = partner ? { peer: partner.name, device: partner.device } : {}
  if (op === 'edit' || op === 'restore') {
    const { info, location, device, shared, model } = form.value
    Object.assign(payload, { info, location, device, shared, model })
  }
  if (op === 'restore') payload.create = creating.value
  if (op === 'test') payload.tspl = tspl.value
  for (const q of list) {
    const path = '/' + encodeURIComponent(q.name) + '/'
    const body = { previous: q.device, ...payload }
    if (op === 'bind') body.device = targets.value[q.name]
    try {
      await request(path + op, body)
      if (op === 'restore' && setDefault.value) await request(path + 'default', { previous: body.device })
      results.value.push({ name: q.name })
    } catch (e) {
      results.value.push({ name: q.name, error: e.message })
    }
  }
  shown.value = false
  await refresh()
  busy.value = false
  if (partner) {
    const failure = results.value[0].error
    toast.add({ title: failure || t('queue.swapDone', { first: current.value.name, second: partner.name }),
      color: failure ? 'warning' : 'success' })
    return
  }
  toast.add({ title: results.value.some(r => r.error) ? t('queue.partial') : t('queue.done'), color: results.value.some(r => r.error) ? 'warning' : 'success' })
}

function download() {
  const file = new Blob([JSON.stringify(snapshot(queues.value), null, 2)], { type: 'application/json' })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(file)
  a.download = 'cups-queues.json'
  a.click()
  setTimeout(() => URL.revokeObjectURL(a.href), 1000)
}

async function upload(event) {
  const file = event.target.files[0]
  if (!file) return
  event.target.value = ''
  imported.value = []
  error.value = ''
  try {
    if (file.size > 1024 * 1024) throw Error()
    imported.value = parseSnapshot(await file.text())
  } catch { error.value = t('queue.invalid') }
}

function restore(q) {
  open(queues.value.find(item => item.name === q.name) || { name: q.name, device: '' }, 'restore')
  form.value = { ...q, model: '' }
}
</script>
