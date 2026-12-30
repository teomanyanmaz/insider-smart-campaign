import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import AudienceView from '../views/AudienceView.vue'
import CampaignView from '../views/CampaignView.vue'
import ConsentView from '../views/ConsentView.vue'
import DashboardView from '../views/DashboardView.vue'
import NewCampaignView from '../views/NewCampaignView.vue'
import NotFoundView from '../views/NotFoundView.vue'
import StatusView from '../views/StatusView.vue'

export const routes: RouteRecordRaw[] = [
  { path: '/', redirect: '/campaigns/new' },
  { path: '/campaigns', component: DashboardView },
  { path: '/campaigns/new', component: NewCampaignView },
  { path: '/campaigns/:id(\\d+)', component: CampaignView, props: true },
  { path: '/audience', component: AudienceView },
  { path: '/consent', component: ConsentView },
  { path: '/status',component: StatusView },
  { path: '/:path(.*)*', component: NotFoundView },
]

export const router = createRouter({ history: createWebHistory(), routes })
