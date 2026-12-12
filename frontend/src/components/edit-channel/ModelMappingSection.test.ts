// @vitest-environment jsdom
/* eslint-disable vue/one-component-per-file, vue/require-prop-types */
import { mount } from '@vue/test-utils'
import { defineComponent, nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createVuetify } from 'vuetify'
import * as vuetifyComponents from 'vuetify/components'

import ModelMappingSection from './ModelMappingSection.vue'

vi.mock('../../i18n', () => ({
  useI18n: () => ({
    t: (key: string) => key
  })
}))

interface MappingRow {
  id: number
  source: string
  target: string
  reasoning?: '' | 'none' | 'low' | 'medium' | 'high' | 'xhigh' | 'max'
  noVision?: boolean
}

const passthroughStub = defineComponent({
  template: '<div><slot /></div>'
})

const buttonStub = defineComponent({
  name: 'VBtn',
  emits: ['click'],
  template: '<button @click="$emit(\'click\')"><slot /></button>'
})

const comboboxStub = defineComponent({
  name: 'VCombobox',
  props: ['items', 'label', 'modelValue'],
  emits: ['update:modelValue'],
  template: '<div />'
})

const tooltipStub = defineComponent({
  template: '<div><slot name="activator" :props="{}" /><slot /></div>'
})

const vuetifyStubs = {
  VBtn: buttonStub,
  VCard: passthroughStub,
  VCardText: passthroughStub,
  VCardTitle: passthroughStub,
  VChip: passthroughStub,
  VCombobox: comboboxStub,
  VIcon: passthroughStub,
  VSelect: passthroughStub,
  VTooltip: tooltipStub
}

const sourceModelOptions = [
  { title: 'astra', value: 'astra' },
  { title: 'sol', value: 'sol' },
  { title: 'terra', value: 'terra' }
]

const mountSection = (mappingRows: MappingRow[], useRealCombobox = false) =>
  mount(ModelMappingSection, {
    props: {
      mappingRows,
      sourceModelOptions,
      targetModelOptions: [],
      fetchingModels: false,
      sourceMappingError: '',
      fetchModelsError: '',
      modelMappingHint: '',
      targetModelPlaceholder: '',
      showModelMappingPresets: false,
      showMessagesOpenAIChannelPresets: false,
      showClaudeChannelPresets: false,
      showCodexResponsesChannelPresets: false,
      supportsReasoningMappingOptions: false,
      reasoningEffortOptions: []
    },
    global: {
      components: useRealCombobox ? { VCombobox: vuetifyComponents.VCombobox } : {},
      plugins: useRealCombobox ? [createVuetify({ components: vuetifyComponents })] : [],
      stubs: useRealCombobox ? { ...vuetifyStubs, VCombobox: false } : vuetifyStubs
    }
  })

afterEach(() => vi.unstubAllGlobals())

const findNewMappingInput = (wrapper: ReturnType<typeof mountSection>, label: string) =>
  wrapper.findAllComponents({ name: 'VCombobox' }).find(combobox => combobox.props('label') === label)

describe('ModelMappingSection', () => {
  it('自动去除历史重复源模型并保留最后一项', () => {
    const duplicateRows: MappingRow[] = [
      { id: 1, source: 'sol', target: 'old-target' },
      { id: 2, source: 'astra', target: 'astra-target' },
      { id: 3, source: 'sol', target: 'new-target' }
    ]
    const wrapper = mountSection(duplicateRows)

    const emittedRows = wrapper.emitted('update:mappingRows')?.[0]?.[0] as MappingRow[]
    expect(emittedRows).toEqual([
      { id: 3, source: 'sol', target: 'new-target' },
      { id: 2, source: 'astra', target: 'astra-target' }
    ])
  })

  it('按实时映射行过滤源模型候选并在删除后恢复', async () => {
    const wrapper = mountSection([{ id: 1, source: 'sol', target: 'target' }])
    const sourceInput = findNewMappingInput(wrapper, 'channelEditor.mapping.source.label')

    expect(sourceInput?.props('items')).toEqual([
      { title: 'astra', value: 'astra' },
      { title: 'terra', value: 'terra' }
    ])

    await wrapper.setProps({ mappingRows: [] })
    expect(sourceInput?.props('items')).toEqual(sourceModelOptions)
  })

  it('新增相同源模型时更新原行而不是追加重复行', async () => {
    const wrapper = mountSection([
      { id: 1, source: 'sol', target: 'old-target', noVision: true },
      { id: 2, source: 'astra', target: 'astra-target' }
    ])
    const sourceInput = findNewMappingInput(wrapper, 'channelEditor.mapping.source.label')
    const targetInput = findNewMappingInput(wrapper, 'channelEditor.mapping.target.label')

    sourceInput?.vm.$emit('update:modelValue', 'sol')
    targetInput?.vm.$emit('update:modelValue', 'new-target')
    await nextTick()
    const addButton = wrapper.findAll('button').find(button => button.text().includes('app.actions.add'))
    await addButton?.trigger('click')

    const events = wrapper.emitted('update:mappingRows')
    const emittedRows = events?.[events.length - 1]?.[0] as MappingRow[]
    expect(emittedRows).toHaveLength(2)
    expect(emittedRows[0]).toMatchObject({
      id: 1,
      source: 'sol',
      target: 'new-target',
      noVision: true
    })
    expect(emittedRows[1]).toMatchObject({ id: 2, source: 'astra' })
  })

  it('允许直接手输未列出的源模型和目标并添加', async () => {
    vi.stubGlobal(
      'ResizeObserver',
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      }
    )
    const wrapper = mountSection([], true)
    const comboboxes = wrapper.findAllComponents(vuetifyComponents.VCombobox)

    await comboboxes[0].get('input:not([type="hidden"])').setValue('custom-codex-model')
    await comboboxes[1].get('input:not([type="hidden"])').setValue('custom-upstream-model')
    await nextTick()

    const addButton = wrapper.findAll('button').find(button => button.text().includes('app.actions.add'))
    expect(addButton?.element.disabled).toBe(false)
    await addButton?.trigger('click')

    const events = wrapper.emitted('update:mappingRows')
    const emittedRows = events?.[events.length - 1]?.[0] as MappingRow[]
    expect(emittedRows).toHaveLength(1)
    expect(emittedRows[0]).toMatchObject({
      source: 'custom-codex-model',
      target: 'custom-upstream-model'
    })
  })

  it.each([
    {
      props: { showModelMappingPresets: true, showMessagesOpenAIChannelPresets: true },
      presets: [
        ['DeepSeek', 'deepseek'],
        ['Kimi', 'kimi'],
        ['GLM', 'glm'],
        ['MiniMax', 'minimax']
      ]
    },
    {
      props: { showClaudeChannelPresets: true },
      presets: [
        ['DeepSeek', 'deepseek'],
        ['Kimi', 'kimi'],
        ['GLM', 'glm'],
        ['MiniMax', 'minimax']
      ]
    },
    {
      props: { showCodexResponsesChannelPresets: true },
      presets: [
        ['DeepSeek', 'deepseek'],
        ['Kimi', 'kimi'],
        ['GLM', 'glm'],
        ['MiniMax', 'minimax']
      ]
    }
  ])('按网关约定展示并触发一键预设', async ({ props, presets }) => {
    const wrapper = mountSection([])
    await wrapper.setProps(props)

    const presetButtons = wrapper.findAll('button').filter(button => !button.text().includes('app.actions.add'))
    expect(presetButtons.map(button => button.text())).toEqual(presets.map(([label]) => label))

    for (const button of presetButtons) {
      await button.trigger('click')
    }
    expect(wrapper.emitted('apply-preset')).toEqual(presets.map(([, preset]) => [preset]))
  })
})
