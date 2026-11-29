import type { RouteRecordRaw } from 'vue-router'
import AdminLayout from '@/layouts/AdminLayout.vue'

/**
 * 管理端路由：新增栏目 → 在此数组追加一条记录即可（页面放 views/admin/ 下）。
 * meta.title 用于顶栏标题；菜单渲染见 src/config/menu.ts（与 path 关联）。
 */
export const adminRoutes: RouteRecordRaw[] = [
  {
    path: '/admin',
    component: AdminLayout,
    meta: { requiresAuth: true, roles: ['admin'] },
    children: [
      { path: '', redirect: '/admin/dashboard' },
      {
        path: 'dashboard',
        name: 'admin.dashboard',
        component: () => import('@/views/admin/dashboard.vue'),
        meta: { title: '仪表盘' },
      },
      {
        path: 'servers',
        name: 'admin.servers',
        component: () => import('@/views/admin/servers.vue'),
        meta: { title: '服务器' },
      },
      {
        path: 'servers/create',
        name: 'admin.server-create',
        component: () => import('@/views/admin/servers/ServerCreatePage.vue'),
        meta: { title: '新建服务器', contentType: 'form' },
      },
      {
        path: 'servers/:id',
        name: 'admin.server-detail',
        component: () => import('@/views/admin/servers/ServerDetailPage.vue'),
        meta: { title: '服务器详情' },
      },
      {
        path: 'servers/:id/edit',
        name: 'admin.server-edit',
        component: () => import('@/views/admin/servers/ServerEditPage.vue'),
        meta: { title: '编辑服务器', contentType: 'form' },
      },
      {
        path: 'nodes',
        name: 'admin.nodes',
        component: () => import('@/views/admin/nodes.vue'),
        meta: { title: '接入点' },
      },
      {
        path: 'nodes/create',
        name: 'admin.node-create',
        component: () => import('@/views/admin/nodes/InboundFormPage.vue'),
        meta: { title: '新建入站', contentType: 'form' },
      },
      {
        path: 'nodes/:id/edit',
        name: 'admin.node-edit',
        component: () => import('@/views/admin/nodes/InboundFormPage.vue'),
        meta: { title: '编辑入站', contentType: 'form' },
      },
      {
        path: 'outbounds',
        name: 'admin.outbounds',
        component: () => import('@/views/admin/outbounds.vue'),
        meta: { title: '出站管理' },
      },
      {
        path: 'outbounds/create',
        name: 'admin.outbound-create',
        component: () => import('@/views/admin/outbounds/OutboundFormPage.vue'),
        meta: { title: '新建出站', contentType: 'form' },
      },
      {
        path: 'outbounds/:serverId/:id/edit',
        name: 'admin.outbound-edit',
        component: () => import('@/views/admin/outbounds/OutboundFormPage.vue'),
        meta: { title: '编辑出站', contentType: 'form' },
      },
      {
        path: 'routing',
        name: 'admin.routing',
        component: () => import('@/views/admin/routing.vue'),
        // 画布需要横向空间：跳过默认 1280/1440/1620 的正文限宽
        meta: { title: '路由管理', contentWidth: 'full' },
      },
      {
        path: 'plans',
        name: 'admin.plans',
        component: () => import('@/views/admin/plans.vue'),
        meta: { title: '套餐' },
      },
      {
        path: 'plans/create',
        name: 'admin.plan-create',
        component: () => import('@/views/admin/plans/PlanFormPage.vue'),
        meta: { title: '新建套餐', contentType: 'form' },
      },
      {
        path: 'plans/:id/edit',
        name: 'admin.plan-edit',
        component: () => import('@/views/admin/plans/PlanFormPage.vue'),
        meta: { title: '编辑套餐', contentType: 'form' },
      },
      {
        path: 'certs',
        name: 'admin.certs',
        component: () => import('@/views/admin/certs.vue'),
        meta: { title: '证书管理' },
      },
      {
        path: 'permission-groups',
        name: 'admin.permission-groups',
        component: () => import('@/views/admin/permission-groups.vue'),
        meta: { title: '权限组' },
      },
      {
        path: 'permission-groups/create',
        name: 'admin.permission-group-create',
        component: () => import('@/views/admin/permission-groups/PermissionGroupFormPage.vue'),
        meta: { title: '新建权限组', contentType: 'form' },
      },
      {
        path: 'permission-groups/:id/edit',
        name: 'admin.permission-group-edit',
        component: () => import('@/views/admin/permission-groups/PermissionGroupFormPage.vue'),
        meta: { title: '编辑权限组', contentType: 'form' },
      },
      {
        path: 'sub-templates',
        name: 'admin.sub-templates',
        component: () => import('@/views/admin/sub-templates.vue'),
        meta: { title: '订阅模板' },
      },
      {
        path: 'users',
        name: 'admin.users',
        component: () => import('@/views/admin/users.vue'),
        meta: { title: '用户管理' },
      },
      {
        path: 'users/:id',
        name: 'admin.user-detail',
        component: () => import('@/views/admin/users/UserDetailPage.vue'),
        meta: { title: '用户详情' },
      },
      {
        path: 'users/:id/edit',
        name: 'admin.user-edit',
        component: () => import('@/views/admin/users/UserEditPage.vue'),
        meta: { title: '编辑用户', contentType: 'form' },
      },
      {
        path: 'gift-cards',
        name: 'admin.gift-cards',
        component: () => import('@/views/admin/gift_cards.vue'),
        meta: { title: '礼品卡' },
      },
      {
        path: 'orders',
        name: 'admin.orders',
        component: () => import('@/views/admin/orders.vue'),
        meta: { title: '订单记录' },
      },
      {
        path: 'invitations',
        name: 'admin.invitations',
        component: () => import('@/views/admin/invitations.vue'),
        meta: { title: '邀请码' },
      },
      {
        path: 'audit',
        name: 'admin.audit',
        component: () => import('@/views/admin/audit.vue'),
        meta: { title: '审计日志' },
      },
      {
        path: 'notices',
        name: 'admin.notices',
        component: () => import('@/views/admin/notices.vue'),
        meta: { title: '公告管理' },
      },
      {
        path: 'notices/create',
        name: 'admin.notice-create',
        component: () => import('@/views/admin/notices/NoticeFormPage.vue'),
        meta: { title: '新建公告' },
      },
      {
        path: 'notices/:id/edit',
        name: 'admin.notice-edit',
        component: () => import('@/views/admin/notices/NoticeFormPage.vue'),
        meta: { title: '编辑公告' },
      },
      {
        path: 'settings',
        name: 'admin.settings',
        component: () => import('@/views/admin/settings.vue'),
        meta: { title: '设置' },
      },
      {
        path: 'data-management',
        name: 'admin.data-management',
        component: () => import('@/views/admin/data_management.vue'),
        meta: { title: '数据管理' },
      },
      { path: ':pathMatch(.*)*', redirect: '/admin/dashboard' },
    ],
  },
]