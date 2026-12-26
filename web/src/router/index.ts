import { createRouter, createWebHistory } from 'vue-router'
import AudienceView from '../views/AudienceView.vue'
import NotFoundView from '../views/NotFoundView.vue'
import StatusView from '../views/StatusView.vue'

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', redirect: '/status' },
    { path: '/audience', component: AudienceView },
    { path: '/status', component: StatusView },
    { path: '/:path(.*)*', component: NotFoundView },
  ],
})
