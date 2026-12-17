<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { RuntimeResourcePolicy } from "@/shared/api/generated/openapi/types.gen";
import { coldStartupAuthorizationSeconds } from "./pod-startup-messages";
import { runtimeResourceBounds } from "./environment-form";

const props = defineProps<{
  resources: RuntimeResourcePolicy;
  editing?: boolean;
}>();
const { locale } = useI18n();
const ru = computed(() => locale.value.startsWith("ru"));
const startup = computed(() => {
  const { podStartupSeconds } = props.resources;
  if (podStartupSeconds === undefined || !valid("podStartupSeconds")) return;
  return {
    value: podStartupSeconds,
    maximum: Math.min(podStartupSeconds, coldStartupAuthorizationSeconds),
  };
});
const startupWithinTurn = computed(() => {
  const { podStartupSeconds, turnSeconds } = props.resources;
  return (
    podStartupSeconds !== undefined &&
    turnSeconds !== undefined &&
    valid("podStartupSeconds") &&
    valid("turnSeconds") &&
    podStartupSeconds >= turnSeconds
  );
});

function valid(field: keyof typeof runtimeResourceBounds) {
  const value = props.resources[field];
  const { min, max } = runtimeResourceBounds[field];
  return (
    value !== undefined &&
    Number.isSafeInteger(value) &&
    value >= min &&
    value <= max
  );
}
const entries = computed(() => {
  const size = ru.value ? "МиБ" : "MiB";
  return [
    {
      name: ru.value ? "Процессор" : "CPU",
      unit: "mCPU",
      request: "cpuRequestMilli",
      limit: "cpuLimitMilli",
    },
    {
      name: ru.value ? "Память" : "Memory",
      unit: size,
      request: "memoryRequestMib",
      limit: "memoryLimitMib",
    },
    {
      name: ru.value ? "Временный диск" : "Ephemeral storage",
      unit: size,
      request: "ephemeralStorageRequestMib",
      limit: "ephemeralStorageLimitMib",
    },
  ] as const;
});
const format = computed(() => new Intl.NumberFormat(locale.value));
</script>
<template>
  <div v-if="!editing || startup" class="scheduling-summary">
    <p
      v-if="startup"
      :class="{
        'scheduling-summary__warning': startup.value > startup.maximum,
      }"
      role="status"
    >
      {{
        ru
          ? `Холодный запуск в базовой версии — до ${String(startup.maximum)} с после выдачи допуска.`
          : `Cold start in the base version takes up to ${String(startup.maximum)} s after authorization.`
      }}
      <template v-if="startup.value > startup.maximum">
        {{
          ru
            ? `Значение ${String(startup.value)} с в окружении не продлевает допуск.`
            : `The environment setting of ${String(startup.value)} s does not extend authorization.`
        }}
      </template>
    </p>
    <p
      v-if="startupWithinTurn"
      class="scheduling-summary__warning"
      role="status"
    >
      {{
        ru
          ? "Срок хода может истечь ещё до начала ответа модели. Отведите на отдельный ход время и для запуска, и для ответа. Учитывайте верхний предел контроллера."
          : "Startup is part of a standalone turn. The turn may expire before the model can respond. Allow time for both startup and the response within the controller limit."
      }}
    </p>
    <details v-if="!editing">
      <summary>
        {{
          ru ? "Какие ресурсы нужны для запуска" : "Resources needed to start"
        }}
      </summary>
      <table>
        <caption>
          {{
            ru ? "Ресурсы окружения" : "Environment resources"
          }}
        </caption>
        <thead>
          <tr>
            <th scope="col">{{ ru ? "Ресурс" : "Resource" }}</th>
            <th scope="col">{{ ru ? "Запрос" : "Request" }}</th>
            <th scope="col">{{ ru ? "Лимит" : "Limit" }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="entry in entries" :key="entry.request">
            <th scope="row">{{ entry.name }}</th>
            <td v-for="key in [entry.request, entry.limit]" :key="key">
              {{
                valid(key)
                  ? format.format(resources[key]) + " " + entry.unit
                  : "—"
              }}
            </td>
          </tr>
        </tbody>
      </table>
      <p>
        {{
          ru
            ? "Для размещения нужны запрошенные ресурсы, место для служебных контейнеров и свободный слот Pod на одном подходящем узле. Лимит ограничивает потребление после запуска."
            : "Requests, runtime overhead and a free Pod slot must fit on one eligible node. Limits cap usage after startup."
        }}
      </p>
      <p>
        {{
          ru
            ? "Если ресурсы заняты, запуск продолжится автоматически. Если запрос не помещается ни на одном узле, попросите администратора увеличить ёмкость или выберите окружение с меньшими запросами для нового запуска."
            : "If resources are busy, execution resumes automatically. If no node can fit the request, ask an administrator for capacity or choose an environment with smaller requests for a new run."
        }}
      </p>
    </details>
  </div>
</template>
<style scoped>
.scheduling-summary {
  min-width: 0;
  overflow-wrap: anywhere;
  line-height: 1.5;
}
.scheduling-summary summary {
  cursor: pointer;
  font-weight: 600;
}
.scheduling-summary table {
  border-collapse: collapse;
  width: 100%;
  table-layout: fixed;
  font-variant-numeric: tabular-nums;
}
.scheduling-summary th,
.scheduling-summary td {
  text-align: start;
  border-bottom: 1px solid var(--hairline);
  padding: 6px 3px;
}
.scheduling-summary caption {
  text-align: start;
  color: var(--muted);
  padding-block: 8px;
}
.scheduling-summary p {
  margin: 8px 0;
}
.scheduling-summary__warning {
  border-inline-start: 3px solid var(--accent);
  padding-inline-start: 10px;
}
</style>
