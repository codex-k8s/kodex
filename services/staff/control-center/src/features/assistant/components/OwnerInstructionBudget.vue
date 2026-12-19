<script setup lang="ts">
import { ownerInstructionLimit } from "../owner-instructions";

defineProps<{ bytes: number }>();
</script>

<template>
  <p v-if="bytes > ownerInstructionLimit" role="alert">
    {{
      $t("administration.instructionOverflow", {
        bytes: bytes - ownerInstructionLimit,
      })
    }}
  </p>
  <small v-else>
    {{
      $t("administration.instructionBudget", {
        bytes,
        limit: ownerInstructionLimit,
      })
    }}
  </small>
</template>
