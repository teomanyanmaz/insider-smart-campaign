<template>
  <header>
    <span class="brand">
      <svg viewBox="0 0 24 18" width="24" height="18" aria-hidden="true"><path d="M2 2h20v14H2z M2 2l10 8 10-8" /></svg>
      Edge campaign
    </span>
    <nav aria-label="Main">
      <RouterLink to="/campaigns/new" class="new">New campaign</RouterLink>
      <RouterLink to="/campaigns">Dashboard</RouterLink>
      <RouterLink to="/audience">Audience</RouterLink>
      <RouterLink to="/consent">Consent</RouterLink>
      <RouterLink to="/status" class="last">System status</RouterLink>
    </nav>
  </header>
  <main>
    <RouterView />
  </main>
</template>

<style scoped>
header {
  position: sticky;
  top: 0;
  display: flex;
  flex-direction: column;
  height: 100vh;
  padding: 1.25rem 0.875rem;
  overflow-y: auto;
  color: var(--side-text);
  background: var(--side);
}
.brand { display: flex; align-items: center; gap: 0.625rem; padding: 0 0.75rem 1.25rem; font-size: 1.0625rem; font-weight: 700; }
.brand path { fill: none; stroke: currentColor; stroke-width: 2; stroke-linejoin: round; }
nav { display: flex; flex: 1; flex-direction: column; gap: 0.25rem; }
a { padding: 0.5625rem 0.75rem; color: var(--side-text); text-decoration: none; border-radius: 0.5rem; }
a:hover { background: var(--side-active); }
a:focus-visible { outline-color: var(--side-text); }
a.router-link-active { font-weight: 600; background: var(--side-active); }
.new, .new.router-link-active { margin-bottom: 0.75rem; font-weight: 600; color: var(--side); text-align: center; background: var(--side-text); }
.new:hover { background: var(--card); }
.last { margin-top: auto; }

/* Above the page instead of next to it. */
@media (max-width: 60rem) {
  header { position: static; height: auto; padding: 0.75rem 1rem; }
  .brand { padding: 0 0 0.5rem; }
  nav { flex-flow: row wrap; }
  a { padding: 0.625rem 0.75rem; }
  .new, .new.router-link-active, .last { margin: 0; }
}
</style>
