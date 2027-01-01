<script setup lang="ts">
// /admin 父级路由：登录与强制改密页为独立全屏页，其余管理页套用侧边栏布局
const route = useRoute()
const bare = computed(() => route.path === '/admin/login' || route.path === '/admin/force-password')
</script>

<template>
  <AdminLayout v-if="!bare">
    <NuxtPage />
  </AdminLayout>
  <NuxtPage v-else />
</template>
