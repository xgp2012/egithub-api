<script setup lang="ts">
useHead({
  title: 'EGithubAPI',
})

const route = useRoute()
// /admin 下的页面使用独立管理布局（侧边栏 + 登录/改密页），不渲染前台导航
const isAdmin = computed(() => route.path === '/admin' || route.path.startsWith('/admin/'))
</script>

<template>
  <template v-if="isAdmin">
    <NuxtPage />
  </template>
  <AppShell v-else>
    <NuxtPage />
  </AppShell>
</template>
