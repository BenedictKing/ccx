// @vitest-environment jsdom
/* eslint-disable vue/one-component-per-file, vue/require-prop-types */
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h, nextTick } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import SiteOnboardingWizard from './SiteOnboardingWizard.vue'
import api from '../services/api'
import { usePreferencesStore } from '../stores/preferences'
import { ApiError } from '../services/api-helpers'
import type { SiteProvisionPreview } from '../services/api-types'

vi.mock('../i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('../services/api', async () => ({
  ApiError: (await import('../services/api-helpers')).ApiError,
  default: {
    listSiteAccounts: vi.fn(),
    upsertSiteAccount: vi.fn(),
    inspectSiteAccount: vi.fn(),
    previewSiteProvision: vi.fn(),
    provisionSiteAccount: vi.fn()
  }
}))

const box = defineComponent({
  setup(_, { slots }) {
    return () => h('div', slots.default?.())
  }
})
const field = defineComponent({
  name: 'TestField',
  props: ['label', 'modelValue', 'items'],
  emits: ['update:modelValue'],
  setup: () => () => h('div')
})
const button = defineComponent({
  props: ['disabled'],
  emits: ['click'],
  setup(props, { slots, emit }) {
    return () => h('button', { disabled: props.disabled, onClick: () => emit('click') }, slots.default?.())
  }
})
const stepper = defineComponent({
  props: ['modelValue'],
  setup(props, { slots }) {
    return () => h('div', slots[`item.${props.modelValue}`]?.())
  }
})

function renderWizard() {
  return mount(SiteOnboardingWizard, {
    global: {
      stubs: {
        VStepper: stepper,
        VCard: box,
        VCardText: box,
        VRow: box,
        VCol: box,
        VAlert: box,
        VTable: box,
        VIcon: box,
        VChip: box,
        VProgressLinear: box,
        VSelect: field,
        VCombobox: field,
        VTextField: field,
        VCheckboxBtn: field,
        VSwitch: field,
        VBtn: button
      }
    }
  })
}
type Wizard = ReturnType<typeof renderWizard>
async function setField(wrapper: Wizard, label: string, value: unknown) {
  const input = wrapper.findAllComponents(field).find(item => item.props('label') === label)
  expect(input, label).toBeDefined()
  input!.vm.$emit('update:modelValue', value)
  await nextTick()
}
async function click(wrapper: Wizard, label: string) {
  const target = wrapper.findAll('button').find(item => item.text() === label)
  expect(target, label).toBeDefined()
  await target!.trigger('click')
  await flushPromises()
}

const account = { uid: 'account-1', siteType: 'newapi', baseUrl: 'https://relay.example', createdAt: '', updatedAt: '' }
const preview: SiteProvisionPreview = {
  protocol: 'responses',
  groups: [
    {
      group: 'cheap',
      keyName: 'ccx-cheap-key',
      channelName: 'responses-cheap',
      keyAction: 'reuse',
      channelAction: 'update'
    }
  ],
  routing: {
    protocol: 'responses',
    agent: 'codex',
    before: [
      { protocol: 'responses', requestModel: 'sol', models: ['previous-model'], maxAttempts: 2, maxWaitSeconds: 30 }
    ],
    after: [
      {
        protocol: 'responses',
        requestModel: 'sol',
        models: ['model-a', 'model-b'],
        maxAttempts: 6,
        maxWaitSeconds: 90
      },
      {
        protocol: 'responses',
        requestModel: 'direct-model',
        models: ['direct-model'],
        maxAttempts: 6,
        maxWaitSeconds: 90
      },
      {
        protocol: 'responses',
        requestModel: 'fb-model',
        models: ['fb-model', 'fb-next'],
        maxAttempts: 6,
        maxWaitSeconds: 90
      }
    ]
  }
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  setActivePinia(createPinia())
  vi.mocked(api.listSiteAccounts).mockResolvedValue({ accounts: [] })
  vi.mocked(api.upsertSiteAccount).mockResolvedValue({ account })
  vi.mocked(api.inspectSiteAccount).mockResolvedValue({
    account,
    verified: true,
    keys: [],
    groups: [
      { name: 'cheap', ratio: 0.5, models: ['model-a', 'model-b'] },
      { name: 'expensive', ratio: 2, models: ['model-a'] }
    ]
  })
  vi.mocked(api.previewSiteProvision).mockResolvedValue(preview)
  vi.mocked(api.provisionSiteAccount).mockResolvedValue({ accountUID: 'account-1', protocol: 'responses', groups: [] })
})

async function reachReview() {
  const wrapper = renderWizard()
  await flushPromises()
  await setField(wrapper, 'siteOnboarding.baseUrl', 'https://relay.example')
  await setField(wrapper, 'siteOnboarding.accessToken', 'management-token')
  await click(wrapper, 'siteOnboarding.verifyAndContinue')
  await setField(wrapper, 'siteOnboarding.targetModels', ['model-a', 'model-b'])
  await click(wrapper, 'siteOnboarding.next')
  await setField(wrapper, 'siteOnboarding.allowFallback', true)
  await click(wrapper, 'siteOnboarding.reviewChanges')
  return wrapper
}

describe('站点接入向导', () => {
  it('分组 Key 被本地渠道在用时默认绑定该渠道，并按开关决定新渠道位置', async () => {
    vi.mocked(api.inspectSiteAccount).mockResolvedValue({
      account,
      verified: true,
      keys: [
        {
          id: 7,
          name: 'manual',
          group: 'cheap',
          status: 1,
          model_limits_enabled: false,
          model_limits: '',
          localUses: [{ protocol: 'responses', channelUid: 'uid-1', channelName: 'zero-pro', enabled: true }]
        }
      ],
      groups: [{ name: 'cheap', ratio: 0.5, models: ['model-a'] }]
    })
    const wrapper = renderWizard()
    await flushPromises()
    await setField(wrapper, 'siteOnboarding.baseUrl', 'https://relay.example')
    await setField(wrapper, 'siteOnboarding.accessToken', 'management-token')
    await click(wrapper, 'siteOnboarding.verifyAndContinue')
    await setField(wrapper, 'siteOnboarding.targetModels', ['model-a'])
    expect(wrapper.text()).toContain('siteOnboarding.bindExistingChannel')
    await click(wrapper, 'siteOnboarding.next')
    await setField(wrapper, 'addChannel.newChannelPlacementLabel', true)
    const preferences = usePreferencesStore()
    expect(preferences.siteOnboardingPlacement).toBe('bottom')
    expect(preferences.newChannelPlacement).toBe('top')
    await click(wrapper, 'siteOnboarding.reviewChanges')
    expect(api.previewSiteProvision).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({
        existingTokenIds: { cheap: 7 },
        bindChannelUids: { cheap: 'uid-1' },
        placement: 'bottom'
      })
    )
  })

  it('确认前展示复用、渠道变更、覆盖的路由与重试，确认后才保存', async () => {
    const wrapper = await reachReview()
    expect(api.upsertSiteAccount).not.toHaveBeenCalled()
    expect(api.provisionSiteAccount).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('ccx-cheap-key')
    expect(wrapper.text()).toContain('responses-cheap')
    expect(wrapper.text()).toContain('previous-model')
    expect(wrapper.text()).toContain('model-a → model-b')
    expect(wrapper.text()).toContain('siteOnboarding.routing.direct')
    expect(wrapper.text()).not.toContain('direct-model → direct-model')
    expect(wrapper.text()).toContain('siteOnboarding.routing.fallback')
    expect(wrapper.text()).not.toContain('fb-model → fb-model')
    await click(wrapper, 'siteOnboarding.startProvision')
    expect(api.upsertSiteAccount).toHaveBeenCalledOnce()
    expect(api.provisionSiteAccount).toHaveBeenCalledWith(
      'account-1',
      expect.objectContaining({
        agent: 'codex',
        protocol: 'responses',
        models: ['model-a', 'model-b'],
        groups: ['cheap'],
        allowModelFallback: true,
        maxAttempts: 6,
        maxWaitSeconds: 90,
        autoSyncGroups: false
      }),
      preview
    )
    wrapper.unmount()
  })

  it('取消预览不写账号或渠道', async () => {
    const wrapper = await reachReview()
    await click(wrapper, 'siteOnboarding.cancelDraft')
    expect(wrapper.emitted('cancel')).toHaveLength(1)
    expect(api.upsertSiteAccount).not.toHaveBeenCalled()
    expect(api.provisionSiteAccount).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('确认期间计划变更要求重新预览，并提示凭据已保存', async () => {
    vi.mocked(api.provisionSiteAccount).mockRejectedValueOnce(
      new ApiError('Plan changed', 409, { code: 'SITE_PROVISION_PREVIEW_CHANGED' })
    )
    const wrapper = await reachReview()
    await click(wrapper, 'siteOnboarding.startProvision')
    expect(wrapper.text()).toContain('siteOnboarding.credentialsSaved')
    expect(wrapper.text()).toContain('siteOnboarding.previewChanged')
    await click(wrapper, 'siteOnboarding.reviewChanges')
    await click(wrapper, 'siteOnboarding.startProvision')
    expect(api.upsertSiteAccount).toHaveBeenCalledOnce()
    expect(api.provisionSiteAccount).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('只勾选分组即可使用该组的全部模型并直接预览', async () => {
    vi.mocked(api.inspectSiteAccount).mockResolvedValue({
      account,
      verified: true,
      keys: [],
      groups: [
        { name: 'cheap', ratio: 0.5, models: ['model-a', 'model-b', 'gpt-5.2', 'gpt-6.3-astra'] },
        { name: 'other', ratio: 0.8, models: ['model-a', 'model-c'] },
        { name: 'expensive', ratio: 2, models: ['model-a'] }
      ]
    })
    const wrapper = renderWizard()
    await flushPromises()
    await setField(wrapper, 'siteOnboarding.baseUrl', 'https://relay.example')
    await setField(wrapper, 'siteOnboarding.accessToken', 'management-token')
    await click(wrapper, 'siteOnboarding.verifyAndContinue')

    const checkbox = (group: string) => wrapper.findAllComponents(field).find(c => c.attributes('value') === group)!
    const models = () => wrapper.findAllComponents(field).find(c => c.props('label') === 'siteOnboarding.targetModels')!
    const action = (label: string) => wrapper.findAll('button').find(item => item.text() === label)!.element
    expect(checkbox('cheap').attributes('disabled')).toBe('false')
    expect(checkbox('expensive').attributes('disabled')).toBe('true')

    checkbox('cheap').vm.$emit('update:modelValue', ['cheap'])
    await nextTick()
    expect(models().props('items')).toEqual(['gpt-6.3-astra', 'gpt-5.2', 'model-b', 'model-a'])
    expect(checkbox('cheap').props('modelValue')).toEqual(['cheap'])

    expect(action('siteOnboarding.next').disabled).toBe(false)
    expect(wrapper.text()).toContain('siteOnboarding.defaultTargetModels')

    await click(wrapper, 'siteOnboarding.next')
    expect(models().props('modelValue')).toEqual([])
    expect(models().props('items')).toEqual(['gpt-6.3-astra', 'gpt-5.2', 'model-b', 'model-a'])
    expect(action('siteOnboarding.reviewChanges').disabled).toBe(false)
    await click(wrapper, 'siteOnboarding.reviewChanges')
    expect(api.previewSiteProvision).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({
        groups: ['cheap'],
        models: ['gpt-6.3-astra', 'gpt-5.2', 'model-b', 'model-a'],
        excludeGroups: ['other', 'expensive'],
        allowModelFallback: false
      })
    )
    expect(vi.mocked(api.previewSiteProvision).mock.calls[0][1]).not.toHaveProperty('modelMapping')
    wrapper.unmount()
  })

  it('继续时选用唯一的候选模型，不额外勾选支持同一模型的分组', async () => {
    vi.mocked(api.inspectSiteAccount).mockResolvedValue({
      account,
      verified: true,
      keys: [],
      groups: [
        { name: 'cheap', ratio: 0.5, models: ['model-a'] },
        { name: 'other', ratio: 0.8, models: ['model-a'] }
      ]
    })
    const wrapper = renderWizard()
    await flushPromises()
    await setField(wrapper, 'siteOnboarding.baseUrl', 'https://relay.example')
    await setField(wrapper, 'siteOnboarding.accessToken', 'management-token')
    await click(wrapper, 'siteOnboarding.verifyAndContinue')
    const cheap = wrapper.findAllComponents(field).find(c => c.attributes('value') === 'cheap')!
    cheap.vm.$emit('update:modelValue', ['cheap'])
    await nextTick()
    expect(wrapper.text()).toContain('siteOnboarding.defaultTargetModels')
    await click(wrapper, 'siteOnboarding.next')
    await click(wrapper, 'siteOnboarding.reviewChanges')
    expect(api.previewSiteProvision).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ groups: ['cheap'], models: ['model-a'] })
    )
    wrapper.unmount()
  })

  it('管理令牌无法查询分组时留在凭据步骤', async () => {
    vi.mocked(api.inspectSiteAccount).mockResolvedValue({
      account,
      verified: false,
      keys: [],
      groups: [],
      groupsError: '令牌无效'
    })
    const wrapper = renderWizard()
    await flushPromises()
    await setField(wrapper, 'siteOnboarding.baseUrl', 'https://relay.example')
    await setField(wrapper, 'siteOnboarding.accessToken', 'bad-token')
    await click(wrapper, 'siteOnboarding.verifyAndContinue')
    expect(wrapper.text()).toContain('令牌无效')
    expect(
      wrapper
        .findAllComponents(field)
        .find(item => item.props('label') === 'siteOnboarding.accessToken')
        ?.props('modelValue')
    ).toBe('bad-token')
    expect(api.upsertSiteAccount).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('未勾选分组就先选模型时自动勾选匹配分组', async () => {
    const wrapper = renderWizard()
    await flushPromises()
    await setField(wrapper, 'siteOnboarding.baseUrl', 'https://relay.example')
    await setField(wrapper, 'siteOnboarding.accessToken', 'management-token')
    await click(wrapper, 'siteOnboarding.verifyAndContinue')
    await setField(wrapper, 'siteOnboarding.targetModels', ['model-a'])
    const cheap = wrapper.findAllComponents(field).find(c => c.attributes('value') === 'cheap')!
    expect(cheap.props('modelValue')).toEqual(['cheap'])
    wrapper.unmount()
  })

  it('只有推理 Key 且模型列表失败时仍可手动输入模型接入', async () => {
    vi.mocked(api.inspectSiteAccount).mockResolvedValue({
      account: { ...account, credentialMode: 'key' },
      verified: false,
      keys: [],
      groups: [{ name: 'imported', ratio: null, models: [] }],
      error: 'manual model required'
    })
    const wrapper = renderWizard()
    await flushPromises()
    await setField(wrapper, 'siteOnboarding.credentialMode', 'key')
    await setField(wrapper, 'siteOnboarding.baseUrl', 'https://relay.example')
    await setField(wrapper, 'siteOnboarding.inferenceKey', 'sk-inference')
    await click(wrapper, 'siteOnboarding.verifyAndContinue')
    expect(wrapper.text()).toContain('siteOnboarding.chooseTargetModel')
    expect(wrapper.findAll('button').find(item => item.text() === 'siteOnboarding.next')?.element.disabled).toBe(true)
    await setField(wrapper, 'siteOnboarding.targetModels', ['chosen-model'])
    await click(wrapper, 'siteOnboarding.next')
    await click(wrapper, 'siteOnboarding.reviewChanges')
    await click(wrapper, 'siteOnboarding.startProvision')
    expect(api.inspectSiteAccount).toHaveBeenCalledWith(expect.objectContaining({ credentialMode: 'key' }))
    expect(api.provisionSiteAccount).toHaveBeenCalledWith(
      'account-1',
      expect.objectContaining({ groups: ['imported'], models: ['chosen-model'], allowModelFallback: false }),
      preview
    )
    wrapper.unmount()
  })
})
