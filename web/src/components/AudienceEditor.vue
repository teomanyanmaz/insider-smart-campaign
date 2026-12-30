<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import { openCampaign, previewRule, setRule, type Campaign, type OpenedCampaign } from '../api/campaign'
import type { Condition } from '../api/segment'
import { turkishTime } from '../campaign/format'
import { sameRule } from '../segment/draft'
import RuleEditor from './RuleEditor.vue'

const props = defineProps<{ campaign: Campaign }>()
const emit = defineEmits<{
  /** What isn't saved: the new rule, or null while it is unfinished. Undefined when nothing was changed. */
  edit: [rule: Condition[] | null | undefined]
  saved: [campaign: Campaign]
  /** The newest version, after another tab changed the campaign. */
  changed: [campaign: OpenedCampaign]
  cancel: []
  reload: []
  /** A save failed, or only its answer got lost. */
  failed: []
}>()
const title = useTemplateRef<HTMLHeadingElement>('title')
const page = new AbortController()

// What is being edited. The campaign on the page can get newer meanwhile.
const from = ref({ conditions: props.campaign.rule.conditions, version: props.campaign.version })
const rule = ref<Condition[] | undefined>(props.campaign.rule.conditions)
const saving = ref(false)
const problem = ref('')
// A failed save may have worked when only its answer got lost. After several, it can be any of them.
const maybeSaved = ref<Condition[][]>([])

const changed = computed(() =>
  maybeSaved.value.length > 0 || !rule.value || !sameRule(rule.value, from.value.conditions),
)
watch([changed, rule], () => emit('edit', changed.value ? (rule.value ?? null) : undefined))

/** Why the audience can't be saved, or empty. */
const reason = computed(() => {
  if (saving.value) return 'Saving…'
  if (!rule.value) return 'Finish the conditions first.'
  return changed.value ? '' : 'Nothing is changed yet.'
})

function change(edited: Condition[] | undefined) {
  rule.value = edited
  problem.value = ''
}

async function save() {
  if (reason.value || !rule.value) return
  const mine = rule.value
  const { conditions, version } = from.value
  const { id } = props.campaign
  saving.value = true
  problem.value = ''
  // Like for the texts, a newer version is only safe to use when it has the rule this edit
  // started from, or one saved here. Otherwise saving would overwrite an edit from another tab.
  const usable = ({ rule: saved }: Campaign) =>
    [conditions, ...maybeSaved.value].some((known) => sameRule(saved.conditions, known))
  const unclear = { status: 'failed', message: 'Your audience could not be saved. Try again.' } as const
  let answer = await setRule(id, usable(props.campaign) ? props.campaign.version : version, mine, page.signal)
  if (page.signal.aborted) return
  if (answer.status === 'changed') {
    const latest = await openCampaign(String(id), page.signal)
    if (page.signal.aborted) return
    if (latest.status === 'ok') {
      emit('changed', latest.campaign)
      if (latest.campaign.status === 'approved') return // The page closes this editor.
      // Only something else changed, such as the channels.
      if (usable(latest.campaign)) {
        answer = await setRule(id, latest.campaign.version, mine, page.signal)
        if (page.signal.aborted) return
        if (answer.status === 'changed') answer = unclear // Changed once more, in between.
      }
    } else {
      // Nobody knows yet whether the rule was changed, so this must not blame another tab.
      answer = unclear
    }
  }
  saving.value = false
  switch (answer.status) {
    case 'ok':
      emit('saved', answer.campaign)
      break
    case 'changed':
      problem.value =
        'The audience was changed in another tab, so yours is not saved. “Cancel” discards yours and shows the newest one.'
      break
    case 'approved':
      // Only visible when the approved campaign can't be loaded.
      problem.value = 'This campaign is already approved, so your audience was not saved.'
      emit('reload')
      break
    case 'invalid':
      // The preview shows each problem next to its condition.
      problem.value = 'This audience is not valid, so it was not saved. Fix the problems above, then save it again.'
      break
    case 'failed':
      maybeSaved.value.push(mine)
      problem.value = answer.message
      emit('failed')
  }
}

function cancel() {
  if (saving.value) return
  if (maybeSaved.value.length > 0) emit('reload') // The page may still show the rule from before.
  emit('cancel')
}

const mayLeave = () => !changed.value || window.confirm('Your changes to the audience are not saved. Leave without saving?')
onBeforeRouteLeave(mayLeave)
onBeforeRouteUpdate(mayLeave)

function warnBeforeClosing(event: BeforeUnloadEvent) {
  if (changed.value) event.preventDefault()
}

onMounted(() => {
  window.addEventListener('beforeunload', warnBeforeClosing)
  title.value?.focus() // The button that led here is gone.
})
onUnmounted(() => {
  window.removeEventListener('beforeunload', warnBeforeClosing)
  page.abort()
})
</script>

<template>
  <section class="card" aria-labelledby="audience-title" :aria-busy="saving">
    <h2 id="audience-title" ref="title" tabindex="-1">Change audience</h2>
    <p class="note">
      All dates count from when the brief was submitted, <time :datetime="campaign.as_of">{{ turkishTime(campaign.as_of) }}</time>
      (Turkish time), and not from today.
    </p>
    <!-- Not editable while saving, because the editor closes with what was sent. -->
    <div :inert="saving">
      <RuleEditor
        :start="from.conditions" :preview="(conditions, signal) => previewRule(campaign.id, conditions, signal)"
        @change="change" @reload="title?.focus()"
      />
    </div>
    <div class="actions">
      <!-- Not disabled, because that would lose the focus. -->
      <button
        type="button" class="button" :aria-disabled="reason !== ''" aria-describedby="save-audience-reason" @click="save"
      >
        Save audience
      </button>
      <button type="button" class="button" :aria-disabled="saving" @click="cancel">Cancel</button>
      <span id="save-audience-reason" role="status" data-test="save-audience-reason">{{ reason }}</span>
    </div>
    <p v-if="problem" class="problem" role="alert" data-test="audience-problem">{{ problem }}</p>
  </section>
</template>

<style scoped>
section.card { padding: 1rem; }
h2 { margin: 0 0 0.25rem; font-size: 1.125rem; }
p { margin: 0 0 0.75rem; }
.note { font-size: 0.875rem; color: var(--muted); }
.actions { display: flex; flex-wrap: wrap; align-items: center; gap: 0.25rem 0.75rem; margin-top: 1rem; }
.problem { margin: 0.75rem 0 0; }
</style>
