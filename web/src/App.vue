<template>
  <header class="topbar">
    <span class="brand">Campaign Composer</span>
    <nav aria-label="Main">
      <RouterLink to="/campaigns/new">New campaign</RouterLink>
      <RouterLink to="/campaigns">Dashboard</RouterLink>
      <RouterLink to="/audience">Audience</RouterLink>
      <RouterLink to="/status">System status</RouterLink>
    </nav>
  </header>
  <main>
    <RouterView />
  </main>
</template>
