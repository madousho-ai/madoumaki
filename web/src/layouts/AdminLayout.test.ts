import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { defineComponent, h } from 'vue'
import { shellGroup, useCrumbTail } from '../composables/crumb'
import { router as appRouter, staleBundle } from '../router'
import { i18n } from '../i18n'
import { useAuthStore } from '../stores/auth'
import { usePrefsStore } from '../stores/prefs'
import AdminLayout from './AdminLayout.vue'
import { build } from '../buildinfo'
import { PROJECT_URL, docsURL } from '../links'

const api = vi.hoisted(() => ({ getMe: vi.fn(), logout: vi.fn() }))
vi.mock('../api/gen/sdk.gen', () => api)

const Page = { template: '<div data-testid="page" />' }
const TitledPage = { template: '<div><h1 tabindex="-1">Title</h1></div>' }
const NamedPage = defineComponent({
  setup() {
    useCrumbTail(() => '深夜食堂')
    return () => h('div')
  },
})

async function mountLayout(path = '/devices') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      {
        path: '/',
        component: AdminLayout,
        children: [
          { path: '', name: 'home', component: Page },
          { path: 'devices', name: 'devices', component: Page },
          { path: 'groups', name: 'groups', component: Page },
          { path: 'groups/:groupId', name: 'groupHome', component: Page, meta: { nav: 'groups' } },
          { path: 'groups/:groupId/named', name: 'groupNamed', component: NamedPage, meta: { nav: 'groups' } },
          { path: 'groups/:groupId/kv', name: 'groupKV', component: Page, meta: { nav: 'groups', title: 'groupNav.kv' } },
          { path: 'groups/:groupId/blueprints', name: 'groupBlueprints', component: Page, meta: { nav: 'groups', compactSide: true } },
          { path: 'groups/:groupId/blueprints/:blueprintId', name: 'blueprintEditor', component: Page, meta: { nav: 'groups', compactSide: true } },
          { path: 'titled', name: 'titled', component: TitledPage },
          { path: 'my/bots', name: 'myBots', component: Page },
          { path: 'root/groups', name: 'rootGroups', component: Page },
        ],
      },
      { path: '/login', component: Page },
    ],
  })
  await router.push(path)
  await router.isReady()
  const wrapper = mount({ template: '<RouterView />' }, { global: { plugins: [router, i18n] }, attachTo: document.body })
  await flushPromises()
  return { wrapper, router }
}

type Wrapper = Awaited<ReturnType<typeof mountLayout>>['wrapper']

const COLLAPSED = [true, 'false', '展开侧栏', '展开侧栏']
const EXPANDED = [false, 'true', '收起侧栏', '收起侧栏']
const ROOT_NAV_LABELS = ['首页', '我的群', '我的 Bot', '用户设备', '全部群', '准入设置', '用户 Bot', 'LLM上游', '用量', '系统设置', '在线文档', 'GitHub 仓库']

function sideState(wrapper: Wrapper) {
  const toggle = wrapper.get('[data-testid="side-toggle"]')
  return [
    wrapper.get('.shell').classes().includes('side-collapsed'),
    toggle.attributes('aria-expanded'),
    toggle.attributes('aria-label'),
    toggle.attributes('title'),
  ]
}

async function toggleSide(wrapper: Wrapper) {
  await wrapper.get('[data-testid="side-toggle"]').trigger('click')
  await flushPromises()
}

async function go(router: Awaited<ReturnType<typeof mountLayout>>['router'], path: string) {
  await router.push(path)
  await flushPromises()
}

function healthz(status: number, body: unknown) {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { status })))
}

enableAutoUnmount(afterEach)

describe('AdminLayout', () => {
  beforeEach(() => {
    localStorage.clear()
    localStorage.setItem('rg.locale', 'zh-CN')
    setActivePinia(createPinia())
    const auth = useAuthStore()
    auth.me = { telegram_id: 1, display_name: 'alice', is_root: true, scope: 'full' }
    auth.loaded = true
  })

  afterEach(() => {
    localStorage.clear()
    vi.unstubAllGlobals()
    shellGroup.value = null
    staleBundle.value = false
  })

  it('stays on the page and says so when logging out fails, and blocks a second click meanwhile', async () => {
    healthz(200, { status: 'ok' })
    let finish!: (v: unknown) => void
    api.logout.mockReturnValueOnce(new Promise((r) => (finish = r)))
    const { wrapper, router } = await mountLayout()
    const button = wrapper.get('[data-testid="logout"]')
    await button.trigger('click')
    expect(button.attributes('disabled')).toBeDefined()
    finish({ data: undefined, error: {}, response: new Response(null, { status: 500 }) })
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/devices')
    expect(wrapper.get('[data-testid="logout-error"]').text()).toContain('登出没有完成')
    expect(button.attributes('disabled')).toBeUndefined()
  })

  it('goes to the login page after logging out', async () => {
    healthz(200, { status: 'ok' })
    api.logout.mockResolvedValueOnce({ data: undefined, response: new Response(null, { status: 204 }) })
    const { wrapper, router } = await mountLayout()
    await wrapper.get('[data-testid="logout"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/login')
  })

  it('says the service cannot be reached once it had answered before', async () => {
    vi.useFakeTimers()
    try {
      healthz(200, { status: 'ok' })
      const { wrapper } = await mountLayout()
      vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('offline')))
      await vi.advanceTimersByTimeAsync(60_000)
      await flushPromises()
      expect(wrapper.get('[data-testid="health"]').text()).toContain('连不上服务')
    } finally {
      vi.useRealTimers()
    }
  })

  it('has no instance card, and ends the navigation with a docs group linking to the online docs and the GitHub repository', async () => {
    const { wrapper } = await mountLayout()
    expect(wrapper.find('[data-testid="instance"]').exists()).toBe(false)
    const groups = wrapper.findAll('.sidebar .nav-group')
    const docs = groups[groups.length - 1]
    expect(docs.get('p').text()).toBe('文档')
    const links = docs.findAll('a')
    expect(links.map((a) => [a.attributes('data-testid'), a.text(), a.attributes('href')])).toEqual([
      ['nav-onlineDocs', '在线文档', docsURL(build.tag)],
      ['nav-github', 'GitHub 仓库', PROJECT_URL],
    ])
    for (const a of links) {
      expect(a.attributes('target')).toBe('_blank')
      expect(a.attributes('rel')).toBe('noopener noreferrer')
    }
  })

  it('offers a skip link that moves focus to the main content', async () => {
    healthz(200, { status: 'ok' })
    const { wrapper } = await mountLayout()
    await wrapper.get('[data-testid="skip-link"]').trigger('click')
    expect(document.activeElement?.id).toBe('main')
  })

  it('names the command button with its visible text', async () => {
    healthz(200, { status: 'ok' })
    const { wrapper } = await mountLayout()
    const button = wrapper.get('.command-button')
    expect(button.attributes('aria-label')).toContain(button.get('span').text().replace('…', ''))
  })

  it('asks to reload when page code could not be loaded', async () => {
    healthz(200, { status: 'ok' })
    const { wrapper } = await mountLayout()
    expect(wrapper.find('[data-testid="stale-bundle"]').exists()).toBe(false)
    staleBundle.value = true
    await flushPromises()
    expect(wrapper.get('[data-testid="stale-bundle"]').text()).toContain('服务已更新')
    expect(wrapper.find('[data-testid="stale-bundle"] button').exists()).toBe(true)
  })

  it('moves focus to the new page title after navigating', async () => {
    healthz(200, { status: 'ok' })
    const { router } = await mountLayout()
    await router.push('/titled')
    await flushPromises()
    expect(document.activeElement?.tagName).toBe('H1')
  })

  it('shows the group and the page inside it in the breadcrumb', async () => {
    healthz(200, { status: 'ok' })
    shellGroup.value = { id: 12, title: '深夜食堂', actions: [] }
    const { wrapper } = await mountLayout('/groups/12/kv')
    const links = wrapper.findAll('.crumb a')
    expect(links.map((a) => [a.text(), a.attributes('href')])).toEqual([
      ['我的群', '/groups'],
      ['深夜食堂', '/groups/12'],
    ])
    expect(wrapper.get('[data-testid="crumb-tail"]').text()).toBe('群KV库')
  })

  it('leads back to All groups when the group was opened from there', async () => {
    healthz(200, { status: 'ok' })
    const { wrapper, router } = await mountLayout('/root/groups')
    shellGroup.value = { id: 12, title: '深夜食堂', actions: [] }
    await router.push('/groups/12/kv')
    await flushPromises()
    expect(wrapper.get('.crumb a').attributes('href')).toBe('/root/groups')
    expect(wrapper.get('.nav-link[aria-current="page"]').text()).toContain('全部群')
  })

  it('marks the current page in the sidebar and breadcrumb', async () => {
    healthz(200, { status: 'ok' })
    const { wrapper } = await mountLayout()
    const current = wrapper.get('.nav-link[aria-current="page"]')
    expect(current.text()).toContain('用户设备')
    expect(wrapper.get('.crumb b').text()).toBe('用户设备')
    expect(wrapper.get('[data-testid="root-tag"]').text()).toBe('Root')
  })

  it('shows the real health status', async () => {
    healthz(200, { status: 'ok' })
    const { wrapper } = await mountLayout()
    expect(wrapper.get('[data-testid="health"]').text()).toContain('运行正常')
  })

  it('names the failed components when unhealthy', async () => {
    healthz(503, { status: 'unavailable', failed: ['valkey'] })
    const { wrapper } = await mountLayout()
    expect(wrapper.get('[data-testid="health"]').text()).toContain('valkey 不可用')
  })

  it('shows the build and the project link, and offers a reload once the served front end changes', async () => {
    const entry = document.createElement('script')
    entry.type = 'module'
    entry.setAttribute('src', '/assets/index-aaa.js')
    document.head.append(entry)
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string) =>
        Promise.resolve(
          url === '/healthz'
            ? new Response(JSON.stringify({ status: 'ok' }))
            : new Response('<html><head><script type="module" src="/assets/index-bbb.js"></script></head></html>'),
        ),
      ),
    )
    try {
      const { wrapper } = await mountLayout()
      expect(wrapper.get('[data-testid="build-label"]').text()).toBe('dev')
      expect(wrapper.get('[data-testid="project-link"]').attributes('href')).toBe('https://github.com/madousho-ai/madoumaki')
      expect(wrapper.get('[data-testid="outdated"]').text()).toContain('服务已更新')
    } finally {
      entry.remove()
    }
  })

  it('shows no status when health cannot be read', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('offline')))
    const { wrapper } = await mountLayout()
    expect(wrapper.find('[data-testid="health"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('运行正常')
  })

  it('opens the command palette with Ctrl+K and navigates with the keyboard', async () => {
    healthz(200, { status: 'ok' })
    const { router } = await mountLayout()
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true }))
    await flushPromises()
    const input = document.querySelector<HTMLInputElement>('[data-testid="command-palette"] input')
    expect(input).not.toBeNull()
    input!.value = '首页'
    input!.dispatchEvent(new Event('input'))
    await flushPromises()
    const rows = document.querySelectorAll('[data-testid="command-palette"] [role="option"]')
    expect(rows).toHaveLength(1)
    input!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }))
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/')
  })

  it('says so when no page matches', async () => {
    healthz(200, { status: 'ok' })
    await mountLayout()
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true }))
    await flushPromises()
    const input = document.querySelector<HTMLInputElement>('[data-testid="command-palette"] input')!
    input.value = 'zzz'
    input.dispatchEvent(new Event('input'))
    await flushPromises()
    expect(document.querySelector('[data-testid="command-palette"]')?.textContent).toContain('没有匹配的页面')
  })

  it('shows the Root navigation group only to Root', async () => {
    healthz(200, { status: 'ok' })
    const { wrapper } = await mountLayout()
    expect(wrapper.find('a[href="/root/groups"]').exists()).toBe(true)
    expect(wrapper.find('a[href="/root/access"]').exists()).toBe(true)
    wrapper.unmount()
    useAuthStore().me = { telegram_id: 2, display_name: 'bob', is_root: false, scope: 'full' }
    const { wrapper: plain } = await mountLayout()
    expect(plain.find('a[href="/root/groups"]').exists()).toBe(false)
    expect(plain.find('a[href="/root/access"]').exists()).toBe(false)
    expect(plain.find('a[href="/groups"]').exists()).toBe(true)
  })

  it('keeps only My bots and devices in the navigation and the command palette for a bots-only user', async () => {
    healthz(200, { status: 'ok' })
    useAuthStore().me = { telegram_id: 3, display_name: 'carol', is_root: false, scope: 'bots' }
    const { wrapper } = await mountLayout('/my/bots')
    expect(wrapper.findAll('.nav-link').map((a) => a.attributes('href'))).toEqual(['/my/bots', '/devices', docsURL(build.tag), PROJECT_URL])
    expect(wrapper.get('.nav-link[aria-current="page"]').text()).toContain('我的 Bot')
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true }))
    await flushPromises()
    const rows = Array.from(document.querySelectorAll('[data-testid="command-palette"] [role="option"] .path')).map((r) => r.textContent)
    expect(rows).toEqual(['/my/bots', '/devices'])
  })

  it('marks My groups while inside a group', async () => {
    healthz(200, { status: 'ok' })
    const { wrapper } = await mountLayout('/groups/12')
    expect(wrapper.get('.nav-link[aria-current="page"]').text()).toContain('我的群')
    expect(wrapper.get('.crumb b').text()).toBe('我的群')
  })

  it('puts the name a page sets after the section in the breadcrumb, and drops it on leaving', async () => {
    healthz(200, { status: 'ok' })
    const { wrapper, router } = await mountLayout('/groups/12/named')
    expect(wrapper.get('.crumb a').attributes('href')).toBe('/groups')
    expect(wrapper.get('.crumb a').text()).toBe('我的群')
    expect(wrapper.get('[data-testid="crumb-tail"]').text()).toBe('深夜食堂')
    await router.push('/devices')
    await flushPromises()
    expect(wrapper.find('[data-testid="crumb-tail"]').exists()).toBe(false)
    expect(wrapper.get('.crumb b').text()).toBe('用户设备')
  })

  it('shows service unavailable with retry instead of the page when login status is unknown', async () => {
    healthz(200, { status: 'ok' })
    const auth = useAuthStore()
    auth.status = 'unavailable'
    const { wrapper } = await mountLayout()
    expect(wrapper.get('[data-testid="unavailable"]').text()).toContain('服务暂不可用')
    expect(wrapper.find('[data-testid="page"]').exists()).toBe(false)
    api.getMe.mockResolvedValueOnce({ data: auth.me, response: new Response(null, { status: 200 }) })
    await wrapper.get('[data-testid="retry"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="unavailable"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="page"]').exists()).toBe(true)
  })

  it('goes to the login page when the retry finds the session gone', async () => {
    healthz(200, { status: 'ok' })
    useAuthStore().status = 'unavailable'
    const { wrapper, router } = await mountLayout()
    api.getMe.mockResolvedValueOnce({ data: undefined, error: {}, response: new Response(null, { status: 401 }) })
    await wrapper.get('[data-testid="retry"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/login')
    expect(router.currentRoute.value.query.next).toBe('/devices')
  })

  describe('sidebar toggle', () => {
    beforeEach(() => {
      healthz(200, { status: 'ok' })
    })

    function navTitles(wrapper: Wrapper) {
      return wrapper.findAll('.sidebar .nav-link').map((a) => a.attributes('title'))
    }

    it('starts expanded with no stored preference, controls the sidebar, and puts no tooltips on the navigation', async () => {
      const { wrapper } = await mountLayout('/devices')
      expect(sideState(wrapper)).toEqual(EXPANDED)
      expect(wrapper.get('[data-testid="side-toggle"]').attributes('aria-controls')).toBe('sidebar')
      expect(wrapper.find('#sidebar').exists()).toBe(true)
      expect(navTitles(wrapper)).toEqual(Array(12).fill(undefined))
      expect(wrapper.get('.sidebar .avatar').attributes('title')).toBeUndefined()
      expect(localStorage.getItem('rg.sideCollapsed')).toBeNull()
    })

    it('collapses and expands on an ordinary page and stores the choice as 1 and 0', async () => {
      const { wrapper } = await mountLayout('/devices')
      await toggleSide(wrapper)
      expect(sideState(wrapper)).toEqual(COLLAPSED)
      expect(localStorage.getItem('rg.sideCollapsed')).toBe('1')
      expect(usePrefsStore().sideCollapsed).toBe(true)
      expect(navTitles(wrapper)).toEqual(ROOT_NAV_LABELS)
      expect(wrapper.get('.sidebar .avatar').attributes('title')).toBe('alice')

      await toggleSide(wrapper)
      expect(sideState(wrapper)).toEqual(EXPANDED)
      expect(localStorage.getItem('rg.sideCollapsed')).toBe('0')
      expect(usePrefsStore().sideCollapsed).toBe(false)
      expect(navTitles(wrapper)).toEqual(Array(12).fill(undefined))
    })

    it.each([
      ['1', COLLAPSED],
      ['0', EXPANDED],
      ['true', EXPANDED],
    ])('starts from the stored preference %j', async (stored, expected) => {
      localStorage.setItem('rg.sideCollapsed', stored)
      const { wrapper } = await mountLayout('/devices')
      expect(sideState(wrapper)).toEqual(expected)
    })

    it('keeps the preference across ordinary pages', async () => {
      const { wrapper, router } = await mountLayout('/devices')
      await toggleSide(wrapper)
      await go(router, '/groups/12/kv')
      expect(sideState(wrapper)).toEqual(COLLAPSED)
      await go(router, '/groups')
      expect(sideState(wrapper)).toEqual(COLLAPSED)
    })

    it.each(['/groups/12/blueprints', '/groups/12/blueprints/7'])('collapses %s on arrival although the preference is expanded, without storing anything', async (path) => {
      localStorage.setItem('rg.sideCollapsed', '0')
      const { wrapper } = await mountLayout(path)
      expect(sideState(wrapper)).toEqual(COLLAPSED)
      expect(navTitles(wrapper)).toEqual(ROOT_NAV_LABELS)
      expect(localStorage.getItem('rg.sideCollapsed')).toBe('0')
      expect(usePrefsStore().sideCollapsed).toBe(false)
    })

    it('collapses when navigating into a blueprint page from an expanded ordinary page', async () => {
      const { wrapper, router } = await mountLayout('/groups/12/kv')
      expect(sideState(wrapper)).toEqual(EXPANDED)
      await go(router, '/groups/12/blueprints')
      expect(sideState(wrapper)).toEqual(COLLAPSED)
    })

    it('toggles a blueprint page for this visit only, and collapses it again on a later visit', async () => {
      const { wrapper, router } = await mountLayout('/groups/12/blueprints')
      await toggleSide(wrapper)
      expect(sideState(wrapper)).toEqual(EXPANDED)
      expect(localStorage.getItem('rg.sideCollapsed')).toBeNull()
      expect(usePrefsStore().sideCollapsed).toBe(false)

      await toggleSide(wrapper)
      expect(sideState(wrapper)).toEqual(COLLAPSED)
      await toggleSide(wrapper)
      expect(sideState(wrapper)).toEqual(EXPANDED)
      expect(localStorage.getItem('rg.sideCollapsed')).toBeNull()

      await go(router, '/devices')
      expect(sideState(wrapper)).toEqual(EXPANDED)
      await go(router, '/groups/12/blueprints')
      expect(sideState(wrapper)).toEqual(COLLAPSED)
      expect(localStorage.getItem('rg.sideCollapsed')).toBeNull()
    })

    it('keeps the override while moving between blueprint pages', async () => {
      const { wrapper, router } = await mountLayout('/groups/12/blueprints')
      await toggleSide(wrapper)
      await go(router, '/groups/12/blueprints/7')
      expect(sideState(wrapper)).toEqual(EXPANDED)
      await go(router, '/groups/12/blueprints/8')
      expect(sideState(wrapper)).toEqual(EXPANDED)
      await go(router, '/groups/12/blueprints')
      expect(sideState(wrapper)).toEqual(EXPANDED)
    })

    it('goes back to the stored collapsed preference after expanding a blueprint page and leaving it', async () => {
      localStorage.setItem('rg.sideCollapsed', '1')
      const { wrapper, router } = await mountLayout('/groups/12/blueprints')
      expect(sideState(wrapper)).toEqual(COLLAPSED)
      await toggleSide(wrapper)
      expect(sideState(wrapper)).toEqual(EXPANDED)
      expect(localStorage.getItem('rg.sideCollapsed')).toBe('1')
      await go(router, '/groups/12/kv')
      expect(sideState(wrapper)).toEqual(COLLAPSED)
      expect(usePrefsStore().sideCollapsed).toBe(true)
    })

    it('stores a toggle made on an ordinary page after leaving a blueprint page', async () => {
      const { wrapper, router } = await mountLayout('/groups/12/blueprints')
      await toggleSide(wrapper)
      await go(router, '/devices')
      await toggleSide(wrapper)
      expect(sideState(wrapper)).toEqual(COLLAPSED)
      expect(localStorage.getItem('rg.sideCollapsed')).toBe('1')
    })

    it('marks exactly the blueprint routes of the app router as compact', () => {
      expect(
        ['/groups/1/blueprints', '/groups/1/blueprints/7', '/groups/1', '/groups/1/kv', '/groups/1/records', '/devices', '/'].map(
          (p) => appRouter.resolve(p).meta.compactSide,
        ),
      ).toEqual([true, true, undefined, undefined, undefined, undefined, undefined])
    })
  })
})
