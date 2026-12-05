<script setup lang="ts">
import MediaWorkspaceShell from "./MediaWorkspaceShell.vue";
import { useMediaWorkspaceRoute } from "./useMediaWorkspaceRoute";
import PullProxyPanel from "./ingress/PullProxyPanel.vue";
import ProxyPanel from "./ingress/ProxyPanel.vue";
import PushIngestPanel from "./ingress/PushIngestPanel.vue";

const workspace = useMediaWorkspaceRoute("ingress");
const views = [
  { key: "pull", label: "拉流代理", description: "外部源接入" },
  { key: "ingest", label: "推流接入", description: "接收第三方推流" },
  { key: "push", label: "流转发", description: "推给外部服务器" }
];

// 三个视图都是「节点是每一行的属性」的列表页，节点选择器在各自面板的筛选栏里，
// 顶部再放一个只会出现两个互不同步的节点状态。
</script>

<template>
  <MediaWorkspaceShell
    :title="workspace.definition.title"
    description="统一管理拉流、推流接入与流转发，节点级写操作要求明确范围。"
    :views="views.filter(view => workspace.allowedViews.value.includes(view.key))"
    :active-view="workspace.activeView.value"
    :scope="workspace.scope.value"
    :nodes="workspace.nodes.value"
    :status="workspace.status.value"
    :status-text="workspace.statusText.value"
    :last-success-at="workspace.lastSuccessAt.value"
    :auto-refresh="workspace.autoRefresh.value"
    :scope-loading="workspace.scopeLoading.value"
    :scope-error="workspace.scopeError.value ? '节点目录刷新失败' : ''"
    :show-scope="false"
    :allow-all="false"
    :requires-node="true"
    @update:active-view="workspace.setActiveView"
    @update:scope="workspace.setScope"
    @update:auto-refresh="workspace.autoRefresh.value = $event"
    @refresh="workspace.refreshScope"
    @refresh-scope="workspace.refreshScope"
  >
    <template #pull="{ active }">
      <PullProxyPanel :active="active" :nodes="workspace.nodes.value" />
    </template>
    <template #ingest="{ active }">
      <PushIngestPanel :active="active" :nodes="workspace.nodes.value" />
    </template>
    <template #push="{ active }"
      ><ProxyPanel
        :active="active"
        kind="push"
        :scope="workspace.scope.value"
        :nodes="workspace.nodes.value"
        node-filter
        @update:scope="workspace.setScope"
    /></template>
  </MediaWorkspaceShell>
</template>
