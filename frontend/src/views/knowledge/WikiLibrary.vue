<template>
  <div class="wiki-library-page">
    <header class="wiki-library-header">
      <div>
        <h1><t-icon name="book-open" /> {{ $t('wikiLibrary.title') }}</h1>
        <p>{{ $t('wikiLibrary.subtitle') }}</p>
      </div>
      <t-input v-model="keyword" clearable class="wiki-library-search"
        :placeholder="$t('wikiLibrary.search')" :aria-label="$t('wikiLibrary.search')">
        <template #prefix-icon><t-icon name="search" /></template>
      </t-input>
    </header>

    <t-loading :loading="loading" :show-overlay="false">
      <div v-if="error" class="wiki-library-state">
        <t-icon name="error-circle" /> {{ error }}
        <t-button variant="text" @click="load">{{ $t('wikiLibrary.retry') }}</t-button>
      </div>
      <div v-else-if="!loading && visiblePages.length === 0" class="wiki-library-empty">
        <t-icon name="book-open" />
        <strong>{{ keyword ? $t('wikiLibrary.noResults') : $t('wikiLibrary.empty') }}</strong>
        <span>{{ keyword ? $t('wikiLibrary.noResultsHint') : $t('wikiLibrary.emptyHint') }}</span>
      </div>
      <div v-else class="wiki-library-grid">
        <article v-for="item in visiblePages" :key="`${item.kb.id}:${item.page.id}`"
          class="wiki-library-card" tabindex="0"
          @click="openPage(item)" @keydown.enter="openPage(item)">
          <div class="wiki-library-card__top">
            <span class="wiki-library-type">{{ item.page.page_type || $t('wikiLibrary.page') }}</span>
            <span class="wiki-library-date">{{ formatDate(item.page.updated_at) }}</span>
          </div>
          <h2>{{ item.page.title || item.page.slug }}</h2>
          <p class="wiki-library-summary">{{ item.page.summary || item.page.content }}</p>
          <footer>
            <t-icon name="folder" /> <span>{{ item.kb.name }}</span>
            <t-icon name="chevron-right" class="wiki-library-arrow" />
          </footer>
        </article>
      </div>
    </t-loading>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { listKnowledgeBases } from '@/api/knowledge-base'
import { listWikiPages, type WikiPage } from '@/api/wiki'

type KB = { id: string; name: string; type?: string; indexing_strategy?: { wiki_enabled?: boolean } }
type WikiEntry = { kb: KB; page: WikiPage }

const router = useRouter()
const loading = ref(false)
const error = ref('')
const keyword = ref('')
const entries = ref<WikiEntry[]>([])
const visiblePages = computed(() => {
  const query = keyword.value.trim().toLocaleLowerCase()
  if (!query) return entries.value
  return entries.value.filter(({ kb, page }) =>
    [kb.name, page.title, page.summary, page.content, page.slug]
      .some(value => value?.toLocaleLowerCase().includes(query)),
  )
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const response: any = await listKnowledgeBases()
    const kbs = (response?.data || []).filter((kb: KB) => kb.indexing_strategy?.wiki_enabled) as KB[]
    const results: WikiEntry[] = []
    // Keep the overview responsive when a workspace contains many wiki bases.
    for (let index = 0; index < kbs.length; index += 5) {
      const batch = kbs.slice(index, index + 5)
      const pages = await Promise.all(batch.map(async kb => {
        const result: any = await listWikiPages(kb.id, {
          page: 1, page_size: 100, sort_by: 'updated_at', sort_order: 'desc',
        })
        return (result?.pages || result?.data?.pages || []).map((page: WikiPage) => ({ kb, page }))
      }))
      results.push(...pages.flat())
    }
    entries.value = results.sort((left, right) =>
      new Date(right.page.updated_at).getTime() - new Date(left.page.updated_at).getTime(),
    )
  } catch (cause: any) {
    error.value = cause?.message || 'Failed to load Wiki pages'
  } finally {
    loading.value = false
  }
}

function openPage(item: WikiEntry) {
  router.push({
    path: `/platform/knowledge-bases/${item.kb.id}`,
    query: { tab: 'wiki', slug: item.page.slug },
  })
}

function formatDate(value?: string) {
  if (!value) return ''
  return new Intl.DateTimeFormat(undefined, { year: 'numeric', month: 'short', day: 'numeric' }).format(new Date(value))
}

onMounted(load)
</script>

<style scoped lang="less">
.wiki-library-page {
  width: min(1180px, calc(100% - 48px));
  margin: 0 auto;
  padding: 34px 0 56px;
  color: var(--td-text-color-primary);
}

.wiki-library-header {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 24px;
  margin-bottom: 26px;

  h1 { display: flex; align-items: center; gap: 10px; margin: 0; font-size: var(--app-text-2xl); font-weight: 650; }
  p { margin: 8px 0 0; color: var(--td-text-color-secondary); font-size: var(--app-text-sm); }
}

.wiki-library-search { width: min(340px, 40vw); }

.wiki-library-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(270px, 1fr)); gap: 16px; }

.wiki-library-card {
  min-height: 188px;
  display: flex;
  flex-direction: column;
  padding: 18px;
  border: 1px solid var(--td-border-level-1-color);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);
  cursor: pointer;
  transition: border-color .16s ease, box-shadow .16s ease, transform .16s ease;

  &:hover, &:focus-visible {
    border-color: var(--td-brand-color);
    box-shadow: 0 8px 24px rgb(0 0 0 / 7%);
    transform: translateY(-2px);
    outline: none;
  }
  h2 { margin: 14px 0 7px; font-size: var(--app-text-lg); font-weight: 600; line-height: 1.4; }
  footer { display: flex; align-items: center; gap: 7px; margin-top: auto; padding-top: 16px; color: var(--td-text-color-secondary); font-size: var(--app-text-xs); }
}

.wiki-library-card__top { display: flex; justify-content: space-between; align-items: center; color: var(--td-text-color-placeholder); font-size: var(--app-text-xs); }
.wiki-library-type { color: var(--td-brand-color); }
.wiki-library-summary { display: -webkit-box; overflow: hidden; margin: 0; color: var(--td-text-color-secondary); font-size: var(--app-text-sm); line-height: 1.6; -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
.wiki-library-arrow { margin-left: auto; }
.wiki-library-empty, .wiki-library-state { display: flex; min-height: 250px; align-items: center; justify-content: center; gap: 12px; color: var(--td-text-color-secondary); }
.wiki-library-empty { flex-direction: column; border: 1px dashed var(--td-border-level-2-color); border-radius: var(--app-radius-md); }
.wiki-library-empty > :first-child { color: var(--td-brand-color); font-size: var(--app-text-3xl); }
.wiki-library-empty strong { color: var(--td-text-color-primary); font-size: var(--app-text-lg); }

@media (max-width: 720px) {
  .wiki-library-page { width: calc(100% - 32px); padding-top: 24px; }
  .wiki-library-header { align-items: stretch; flex-direction: column; gap: 16px; }
  .wiki-library-search { width: 100%; }
}
</style>
