<script setup lang="ts">
import { computed } from "vue";
import type { OfficePreviewResult } from "./office-preview.worker";
type WindowData = Extract<OfficePreviewResult, { kind: "sheet" }>;
const props = defineProps<{
  data: WindowData;
  offsets: number[];
  rowHeight: number;
}>();
const start = computed(() => props.offsets[props.data.columnOffset] ?? 0);
const end = computed(
  () => props.offsets[props.data.columnOffset + props.data.columns.length] ?? 0,
);
const total = computed(() => props.offsets.at(-1) ?? 0);
const trailing = computed(
  () => props.data.rowCount - props.data.rowOffset - props.data.rows.length,
);
</script>
<template>
  <div
    :style="{
      height: (data.rowCount + 1) * rowHeight + 'px',
      width: total + 64 + 'px',
    }"
  >
    <table
      class="sheet-window"
      :style="{ width: total + 64 + 'px', '--row-height': rowHeight + 'px' }"
      :aria-rowcount="data.rowCount + 1"
      :aria-colcount="offsets.length"
    >
      <colgroup>
        <col style="width: 64px" />
        <col v-if="start" :style="{ width: start + 'px' }" />
        <col
          v-for="(column, i) in data.columns"
          :key="column"
          :style="{
            width:
              (offsets[data.columnOffset + i + 1] ?? 0) -
              (offsets[data.columnOffset + i] ?? 0) +
              'px',
          }"
        />
        <col v-if="total > end" :style="{ width: total - end + 'px' }" />
      </colgroup>
      <thead>
        <tr aria-rowindex="1">
          <th scope="col"></th>
          <th v-if="start" aria-hidden="true"></th>
          <th
            v-for="(column, i) in data.columns"
            :key="column"
            :aria-colindex="data.columnOffset + i + 2"
            scope="col"
          >
            {{ column }}
          </th>
          <th v-if="total > end" aria-hidden="true"></th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-if="data.rowOffset"
          aria-hidden="true"
          :style="{ height: data.rowOffset * rowHeight + 'px' }"
        ></tr>
        <tr
          v-for="(row, i) in data.rows"
          :key="data.firstRow + i"
          :aria-rowindex="data.rowOffset + i + 2"
        >
          <th scope="row">{{ data.firstRow + i }}</th>
          <td v-if="start" aria-hidden="true"></td>
          <td
            v-for="(value, j) in row"
            :key="data.columnOffset + j"
            :aria-colindex="data.columnOffset + j + 2"
            :title="value"
            :style="data.fills?.[i]?.[j]"
          >
            {{ value }}
          </td>
          <td v-if="total > end" aria-hidden="true"></td>
        </tr>
        <tr
          v-if="trailing"
          aria-hidden="true"
          :style="{ height: trailing * rowHeight + 'px' }"
        ></tr>
      </tbody>
    </table>
  </div>
</template>
<style scoped>
.sheet-window {
  table-layout: fixed;
  border-spacing: 0;
  border-collapse: separate;
  background: var(--surface);
}
.sheet-window :is(td, th) {
  box-sizing: border-box;
  height: var(--row-height);
  padding: 0 8px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  border-right: 1px solid var(--border);
  border-bottom: 1px solid var(--border);
  text-align: left;
}
.sheet-window th {
  position: sticky;
  z-index: 1;
  background: var(--surface);
  color: var(--muted);
  font-variant-numeric: tabular-nums;
}
.sheet-window thead th {
  top: 0;
  z-index: 2;
}
.sheet-window th:first-child {
  left: 0;
  text-align: right;
}
.sheet-window thead th:first-child {
  z-index: 3;
}
.sheet-window tbody tr:hover :is(td, th) {
  background: var(--accent-soft);
}
</style>
