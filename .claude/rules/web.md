---
paths:
  - "web/**/*.{vue,ts,css}"
---

# Vue rules

ESLint and `vue-tsc` check most style. These are the rules they can't check.

- **Structure:** pages go in `src/views/` and end in `View`. Shared components go in `src/components/`. Split a component when it does more than one job.
- **API calls:** they live in `src/api/` as typed functions, one file per topic. Check the response shape there, so components can trust the types.
- **Types:** they match the Go JSON field names exactly. When one side changes, change the other in the same change.
- **States:** every page that loads data handles loading, empty and error. Errors tell the user what happened and what to do next.
- **Async:** ignore a response that arrives after a newer request or after unmount. Clean up timers and streams on unmount.
- **State:** derive values with `computed` instead of keeping copies in sync with watchers.
- **Validation:** the backend decides what is valid. Checks in the UI only help the user and never replace it.
- **CSS:** use the variables in `src/style.css` for colours. Shared styles go there, and one-off styles go in `<style scoped>`. No CSS framework.
- **Accessibility:** use real `button`, `label` and heading elements. Never show a status by colour alone.
- **Text:** UI text is plain English, written directly in the template. No i18n library.
- **Tests:** put them next to the file as `Name.test.ts`. Test what the user sees, not internals.
