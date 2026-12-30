import { watchEffect } from 'vue'

/** Names the browser tab, so that several open campaigns can be told apart. */
export function usePageTitle(title: () => string) {
  watchEffect(() => { document.title = `${title()} | Campaign Composer` })
}
