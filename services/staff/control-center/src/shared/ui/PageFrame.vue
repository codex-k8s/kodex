<script setup lang="ts">
defineProps<{ title: string; subtitle?: string; eyebrow?: string }>();
</script>

<template>
  <main class="page-frame" tabindex="-1">
    <header
      class="page-header"
      :class="{ 'page-header--standard': !$slots.avatar }"
    >
      <slot name="avatar" />
      <div class="page-header__copy">
        <p v-if="eyebrow" class="eyebrow">{{ eyebrow }}</p>
        <h1 :title="title">{{ title }}</h1>
        <p v-if="subtitle" class="page-header__subtitle">{{ subtitle }}</p>
      </div>
      <div class="page-header__actions"><slot name="actions" /></div>
    </header>
    <slot />
  </main>
</template>

<style scoped>
.page-frame.page-frame {
  width: 100%;
  min-width: 0;
  max-width: none;
  margin: 0;
}
.page-header--standard {
  container: page-header / inline-size;
  flex-wrap: wrap;
  min-width: 0;
}
.page-header__copy {
  min-width: 0;
  flex: 1 1 auto;
  max-width: 100%;
  overflow-wrap: anywhere;
}
.page-header__actions {
  flex: 0 1 auto;
  max-width: 100%;
  overflow-wrap: anywhere;
}
.page-header--standard .page-header__actions:empty {
  display: none;
}
.page-header__actions > :slotted(*) {
  max-width: 100%;
}
@container page-header (width < 640px) {
  .page-header__actions {
    width: 100%;
    justify-content: flex-start;
  }
}
@media (width > 760px) {
  .page-header--standard .page-header__copy {
    flex-basis: 240px;
  }
  .page-header--standard .page-header__actions {
    margin-inline-start: auto;
  }
}
@media (max-width: 760px) {
  .page-header {
    align-items: stretch;
    flex-direction: column;
  }

  .page-header__actions {
    justify-content: flex-start;
  }
}
</style>
