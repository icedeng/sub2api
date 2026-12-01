<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import { list } from '@/api/admin/accounts'
import { getAllIncludingInactive } from '@/api/admin/groups'
import { qualityApi, qualityError } from '@/api/admin/wayvia-quality'
import type { AccountListItem, AdminGroup } from '@/types'

const emit = defineEmits<{ close: []; saved: [] }>()
const page = ref(1)
const total = ref(0)
const search = ref('')
const platform = ref('openai')
const status = ref('')
const group = ref('')
const groups = ref<AdminGroup[]>([])
const rows = ref<AccountListItem[]>([])
const picked = ref<number[]>([])
const error = ref('')
const loading = ref(false)
const busy = ref(false)
const groupNames = computed(() => new Map(groups.value.map(g => [g.id, g.name])))
const columns = [
  { key: 'select', label: '选择' }, { key: 'id', label: '账号 ID' }, { key: 'name', label: '账号' },
  { key: 'platform', label: '平台 / 类型' }, { key: 'groups', label: '分组' },
  { key: 'status', label: '账号状态' }, { key: 'schedulable', label: '调度开关' },
]
const statusLabels: Record<string, string> = { active: '正常', inactive: '停用', disabled: '停用', error: '异常' }

function allowed(a: AccountListItem) {
  return a.platform === 'openai' && !a.parent_account_id && (a.type === 'oauth' || a.type === 'apikey')
}

watch([page, search, platform, status, group], (_, __, onCleanup) => {
  const request = new AbortController()
  loading.value = true
  error.value = ''
  const timer = setTimeout(async () => {
    try {
      const result = await list(page.value, 15, { platform: platform.value, status: status.value, group: group.value, search: search.value.trim(), lite: '1' }, { signal: request.signal })
      if (request.signal.aborted) return
      rows.value = result.items
      total.value = result.total
    } catch (err) {
      if (!request.signal.aborted) error.value = qualityError(err)
    } finally {
      if (!request.signal.aborted) loading.value = false
    }
  }, 180)
  onCleanup(() => { clearTimeout(timer); request.abort() })
}, { immediate: true })

onMounted(async () => {
  try { groups.value = await getAllIncludingInactive() } catch { groups.value = [] }
})

async function save() {
  if (busy.value || !picked.value.length || picked.value.length > 100) return
  busy.value = true
  error.value = ''
  try {
    await qualityApi.setAccounts(picked.value)
    emit('saved')
  } catch (err) {
    error.value = qualityError(err)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseDialog :show="true" title="从账号管理添加" width="wide" @close="!busy && emit('close')">
    <div class="flex flex-wrap gap-2">
      <input v-model="search" class="input min-w-40 flex-1" placeholder="搜索账号名称" aria-label="账号名称" @input="page = 1" />
      <select v-model="platform" class="input w-auto" aria-label="平台" @change="page = 1">
        <option value="">全部平台</option><option value="openai">OpenAI</option>
        <option v-for="name in ['anthropic','gemini','grok','antigravity']" :key="name" :value="name">{{ name }}</option>
      </select>
      <select v-model="group" class="input w-auto max-w-48" aria-label="分组" @change="page = 1">
        <option value="">全部分组</option><option value="-1">未分组</option>
        <option v-for="item in groups" :key="item.id" :value="String(item.id)">{{ item.name }}</option>
      </select>
      <select v-model="status" class="input w-auto" aria-label="状态" @change="page = 1">
        <option value="">全部状态</option><option value="active">正常</option><option value="inactive">停用</option><option value="error">异常</option>
      </select>
    </div>
    <p v-if="error" class="mt-3 text-sm text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
    <div class="mt-3 overflow-hidden rounded-lg border border-gray-200 dark:border-dark-700">
      <DataTable :columns="columns" :data="rows" :loading="loading" row-key="id" :sticky-first-column="false">
        <template #cell-select="{ row }">
          <input v-model="picked" type="checkbox" :value="row.id" :disabled="busy || !allowed(row)"
            :aria-label="`选择 ${row.name}`" class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-600 dark:bg-dark-800" />
        </template>
        <template #cell-id="{ value }"><span class="font-mono text-xs text-gray-500 dark:text-gray-400">#{{ value }}</span></template>
        <template #cell-name="{ value }"><span class="inline-block max-w-40 whitespace-normal break-words font-medium">{{ value }}</span></template>
        <template #cell-platform="{ row }">{{ row.platform }} / {{ row.type }}</template>
        <template #cell-groups="{ row }">
          <span class="inline-block max-w-36 whitespace-normal break-words">{{ row.group_ids?.map((id: number) => groupNames.get(id) || `#${id}`).join('、') || '—' }}</span>
        </template>
        <template #cell-status="{ row }">
          <span class="badge" :class="row.status === 'active' ? 'badge-success' : row.status === 'error' ? 'badge-danger' : 'badge-gray'">{{ statusLabels[row.status] || row.status }}</span>
          <span v-if="!allowed(row)" class="mt-1 block text-xs text-gray-500 dark:text-gray-400">暂不支持检测</span>
        </template>
        <template #cell-schedulable="{ value }">
          <span v-if="value != null" class="badge" :class="value ? 'badge-success' : 'badge-gray'">{{ value ? '已开启' : '已关闭' }}</span>
          <span v-else>—</span>
        </template>
        <template #empty>没有匹配账号</template>
      </DataTable>
    </div>
    <Pagination v-if="total > 15" :page="page" :page-size="15" :total="total" :show-page-size-selector="false" @update:page="page = $event" />
    <template #footer>
      <p v-if="picked.length > 100" class="mr-auto text-sm text-red-600">每次最多添加 100 个账号。</p>
      <button class="btn btn-secondary" :disabled="busy" @click="emit('close')">取消</button>
      <button class="btn btn-primary" :disabled="busy || !picked.length || picked.length > 100" @click="save">添加 {{ picked.length }} 个账号</button>
    </template>
  </BaseDialog>
</template>
