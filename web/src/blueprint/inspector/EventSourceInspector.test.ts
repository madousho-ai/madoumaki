import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import type { BlueprintEvent, GrantSet } from '../../api/gen/types.gen'
import { i18n } from '../../i18n'
import type { EventKind, SourceConfig } from '../config'
import type { Issue } from '../issues'
import EventSourceInspector from './EventSourceInspector.vue'
import { STATIC } from '../../mock/static'

const EVENT_OPTIONS: BlueprintEvent[] = STATIC.blueprint_options.events.map((e) => ({ ...e, blocks: [], default_blocks: [], vars: [] }))

const t = (key: string) => i18n.global.t(key)

const OFF: SourceConfig = { enrich: {} }

type Props = { config?: SourceConfig; events?: BlueprintEvent[]; grants?: GrantSet; warnings?: Issue[]; issues?: Issue[]; readonly?: boolean }

function mountInspector(event: EventKind, props: Props = {}) {
  return mount(EventSourceInspector, { props: { event, config: OFF, events: EVENT_OPTIONS, ...props }, global: { plugins: [i18n] } })
}

const ALL: GrantSet = { references: true, public_pages: true, images: true, personal_channel: true, image_storage: true }

const box = (w: { get: (s: string) => { element: Element } }, id: string) => w.get(`[data-testid="source-${id}"]`).element as HTMLInputElement

const ids = (w: ReturnType<typeof mountInspector>, scope = '') => w.findAll(`${scope} input.rg-switch`).map((i) => i.attributes('data-testid'))

const hintOf = (w: ReturnType<typeof mountInspector>, id: string) =>
  w.get(`[data-testid="enrich-row-${id}"]`).findAll('.hint').map((h) => h.text())

enableAutoUnmount(afterEach)

describe('EventSourceInspector', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  it('draws the enrichment switches each event lists in its config_fields', () => {
    const message = mountInspector('message')
    expect(ids(message)).toEqual(['source-references', 'source-public_pages', 'source-images', 'source-personal_channel'])
    expect(ids(message, '[data-testid="source-enrich"]')).toEqual(ids(message))
    expect(message.get('[data-testid="source-enrich"] > .label').text()).toBe(t('blueprintEditor.source.enrich'))

    expect(ids(mountInspector('member_join'))).toEqual(['source-references', 'source-public_pages', 'source-personal_channel'])
    expect(ids(mountInspector('join_request'))).toEqual(['source-references', 'source-public_pages', 'source-personal_channel'])
  })

  it('reads the event kind from the event prop, not from the config', () => {
    const w = mountInspector('join_request', { events: EVENT_OPTIONS })
    expect(w.find('[data-testid="source-images"]').exists()).toBe(false)
    expect(w.get('[data-testid="source-join-request-hint"]').text()).toBe(t('blueprintEditor.source.joinRequestHint'))
    expect(w.find('[data-testid="member-join-hint"]').exists()).toBe(false)
  })

  it('warns on member join that the bot has to be an admin, and only there', () => {
    const join = mountInspector('member_join')
    expect(join.get('[data-testid="member-join-hint"]').text()).toBe(t('blueprintEditor.memberJoinHint'))
    expect(join.find('[data-testid="source-join-request-hint"]').exists()).toBe(false)
    const message = mountInspector('message')
    expect(message.find('[data-testid="member-join-hint"]').exists()).toBe(false)
    expect(message.find('[data-testid="source-join-request-hint"]').exists()).toBe(false)
  })

  it('only draws the fields the options list, and nothing without options for the event', () => {
    const w = mountInspector('message', { events: [{ ...EVENT_OPTIONS[0], config_fields: ['images'] }] })
    expect(ids(w)).toEqual(['source-images'])
    const none = mountInspector('message', { events: [] })
    expect(ids(none)).toEqual([])
    expect(none.find('[data-testid="source-enrich"]').exists()).toBe(false)
    expect(ids(mountInspector('member_join', { events: [EVENT_OPTIONS[0]] }))).toEqual([])
  })

  it('ignores config_fields that are not enrichment switches', () => {
    const w = mountInspector('message', { events: [{ ...EVENT_OPTIONS[0], config_fields: ['edits', 'sender_profile', 'references'] }] })
    expect(ids(w)).toEqual(['source-references'])
  })

  it('labels the enrichment switches and starts them off', () => {
    const w = mountInspector('message')
    const labels = w.findAll('[data-testid="source-enrich"] .bp-switch > span:first-of-type').map((s) => s.text())
    expect(labels).toEqual([
      t('blueprintEditor.source.references'),
      t('blueprintEditor.source.publicPages'),
      t('blueprintEditor.source.images'),
      t('blueprintEditor.source.personalChannel'),
    ])
    expect(['references', 'public_pages', 'images', 'personal_channel'].map((id) => box(w, id).checked)).toEqual([false, false, false, false])
  })

  it('shows each switch as the enrich config says', () => {
    const w = mountInspector('message', { config: { enrich: { references: true, images: true } }, grants: ALL })
    expect(['references', 'public_pages', 'images', 'personal_channel'].map((id) => box(w, id).checked)).toEqual([true, false, true, false])
  })

  it('says beside images and personal channels what they do', () => {
    const w = mountInspector('message')
    expect(hintOf(w, 'images')).toEqual([t('blueprintEditor.source.imagesHint')])
    expect(hintOf(w, 'references')).toEqual([])
    for (const event of ['message', 'member_join', 'join_request'] as const) {
      expect(hintOf(mountInspector(event, { config: { enrich: { references: true } } }), 'personal_channel')).toEqual([
        t('blueprintEditor.source.personalChannelHint'),
      ])
    }
  })

  it('turns an enrichment switch on inside enrich, keeping the others', async () => {
    const config: SourceConfig = { enrich: { public_pages: true } }
    const w = mountInspector('member_join', { config })
    await w.get('[data-testid="source-references"]').setValue(true)
    expect(w.emitted('update')).toEqual([[{ enrich: { public_pages: true, references: true } }]])
    expect(config).toEqual({ enrich: { public_pages: true } })
  })

  it('turns a switch on from a config with no enrich at all', async () => {
    const w = mountInspector('message', { config: {} })
    await w.get('[data-testid="source-images"]').setValue(true)
    expect(w.emitted('update')).toEqual([[{ enrich: { images: true } }]])
  })

  it('disables every switch when read-only, even one that is on', () => {
    const w = mountInspector('message', { config: { enrich: { references: true, images: true } }, grants: ALL, readonly: true })
    expect(['references', 'public_pages', 'images', 'personal_channel'].map((id) => box(w, id).disabled)).toEqual([true, true, true, true])
  })

  it('disables the switches this group is not granted and says Root has to allow them', () => {
    const w = mountInspector('message', { grants: { ...ALL, images: false, personal_channel: false } })
    expect(box(w, 'images').disabled).toBe(true)
    expect(box(w, 'personal_channel').disabled).toBe(true)
    expect(box(w, 'references').disabled).toBe(false)
    expect(w.get('[data-testid="grant-images"]').text()).toBe(t('blueprintEditor.source.needsGrant'))
    expect(w.get('[data-testid="grant-personal_channel"]').text()).toBe(t('blueprintEditor.source.needsGrant'))
    expect(w.find('[data-testid="grant-references"]').exists()).toBe(false)
  })

  it('treats a missing grant set as everything granted', () => {
    const w = mountInspector('message', { config: { enrich: { references: true } } })
    expect(['references', 'public_pages', 'images', 'personal_channel'].map((id) => box(w, id).disabled)).toEqual([false, false, false, false])
    expect(w.findAll('[data-testid^="grant-"]')).toHaveLength(0)
  })

  it('lets a switch that is on but no longer granted be turned off, and not on again', async () => {
    const on: SourceConfig = { enrich: { images: true } }
    const warnings: Issue[] = [{ path: 'config/enrich/images', code: 'grant_off', param: 'images' }]
    const w = mountInspector('message', { config: on, grants: { ...ALL, images: false }, warnings })
    expect(box(w, 'images').checked).toBe(true)
    expect(box(w, 'images').disabled).toBe(false)
    expect(w.get('[data-testid="not-granted-images"]').text()).toBe(t('blueprintEditor.source.notGranted'))
    await w.get('[data-testid="source-images"]').setValue(false)
    expect(w.emitted('update')).toEqual([[{ enrich: { images: false } }]])

    await w.setProps({ config: { enrich: { images: false } }, warnings: [] })
    expect(box(w, 'images').checked).toBe(false)
    expect(box(w, 'images').disabled).toBe(true)
    expect(w.find('[data-testid="not-granted-images"]').exists()).toBe(false)
    expect(w.get('[data-testid="grant-images"]').text()).toBe(t('blueprintEditor.source.needsGrant'))
  })

  it('shows grant_off only on the switch its path names, and only for that code', () => {
    const warnings: Issue[] = [
      { path: 'config/enrich/images', code: 'grant_off', param: 'images' },
      { path: 'config/images', code: 'grant_off', param: 'images' },
      { path: 'config/enrich/references', code: 'public_pages_inactive' },
      { path: 'config/enrich/references', code: 'not_granted', param: 'references' },
    ]
    const w = mountInspector('message', { config: { enrich: { images: true, references: true } }, grants: ALL, warnings })
    expect(w.findAll('[data-testid^="not-granted-"]').map((e) => e.attributes('data-testid'))).toEqual(['not-granted-images'])
  })

  it('puts a validation issue under the switch its config/enrich path names', () => {
    const issues: Issue[] = [{ path: 'config/enrich/references', code: 'grant_off' }, { path: 'config/references', code: 'required' }]
    const w = mountInspector('message', { config: { enrich: { references: true } }, grants: ALL, issues })
    expect(w.findAll('[data-issue-path]').map((e) => [e.attributes('data-issue-path'), e.element.closest('[data-testid^="enrich-row-"]')?.getAttribute('data-testid')])).toEqual([
      ['config/enrich/references', 'enrich-row-references'],
    ])
  })

  it('leaves every switch usable when everything is granted', () => {
    const w = mountInspector('message', { config: { enrich: { references: true } }, grants: ALL })
    expect(['references', 'public_pages', 'images', 'personal_channel'].map((id) => box(w, id).disabled)).toEqual([false, false, false, false])
    expect(w.findAll('[data-testid^="grant-"]')).toHaveLength(0)
  })

  it('greys out public pages while mentioned and linked profiles are off', async () => {
    const w = mountInspector('message', { grants: ALL })
    expect(box(w, 'public_pages').disabled).toBe(true)
    expect(w.get('[data-testid="enrich-row-public_pages"]').classes()).toContain('is-idle')
    expect(w.findAll('[data-testid="needs-references"]')).toHaveLength(1)
    expect(w.get('[data-testid="needs-references"]').text()).toBe(t('blueprintEditor.source.needsReferences'))

    await w.setProps({ config: { enrich: { references: true } } })
    expect(box(w, 'public_pages').disabled).toBe(false)
    expect(w.get('[data-testid="enrich-row-public_pages"]').classes()).not.toContain('is-idle')
    expect(w.find('[data-testid="needs-references"]').exists()).toBe(false)
  })

  it('still lets public pages be turned off while mentioned and linked profiles are off', async () => {
    const on: SourceConfig = { enrich: { public_pages: true } }
    const w = mountInspector('message', { config: on, grants: ALL })
    expect(box(w, 'public_pages').disabled).toBe(false)
    expect(w.get('[data-testid="needs-references"]').text()).toBe(t('blueprintEditor.source.needsReferences'))
    await w.get('[data-testid="source-public_pages"]').setValue(false)
    expect(w.emitted('update')).toEqual([[{ enrich: { public_pages: false } }]])
  })

  it('says why public pages have no effect in both languages', () => {
    expect(i18n.global.t('graphWarning.public_pages_inactive')).toMatch(/mentioned and linked profiles/i)
    i18n.global.locale.value = 'zh-CN'
    expect(i18n.global.t('graphWarning.public_pages_inactive')).toContain('提及与链接的资料')
  })
})
