<script setup lang="ts">
import type {
  AccessBinding,
  AccessSubject,
  Membership,
} from "@/shared/api/generated/openapi/types.gen";

defineProps<{
  subject: AccessSubject;
  membership?: Membership;
  membershipsUnavailable?: boolean;
  assignmentsIncomplete?: boolean;
  assignments: AccessBinding[];
}>();
</script>

<template>
  <div class="organization-roles">
    <small>{{ $t("access.participants.organizationWide") }}</small>
    <template v-if="subject.kind === 'USER'">
      <small v-if="membershipsUnavailable">{{
        $t("access.participants.presentationUnavailable")
      }}</small>
      <template v-else-if="membership?.active">
        <strong>{{
          $t(`access.platformRoles.${membership.platformRole}`)
        }}</strong>
        <small>{{ $t("access.participants.membershipActive") }}</small>
      </template>
      <small v-else>{{
        $t(
          membership
            ? "access.participants.membershipInactive"
            : "access.participants.noMembership",
        )
      }}</small>
    </template>
    <div v-for="binding in assignments" :key="binding.ref">
      <strong>{{ binding.roleVersion.name }}</strong>
      <small>{{
        binding.subject.kind === "OIDC_GROUP"
          ? $t("access.participants.groupRole", {
              name: binding.subject.displayName,
            })
          : $t("access.participants.directBinding")
      }}</small>
      <small v-if="binding.conditions.requireOwner">{{
        $t("access.bindingsWorkspace.ownerOnly")
      }}</small>
    </div>
    <small v-if="assignmentsIncomplete">{{
      $t("access.participants.assignmentsIncomplete")
    }}</small>
    <span
      v-else-if="
        !assignments.length && !membership?.active && !membershipsUnavailable
      "
      >{{ $t("access.participants.noPlatformRole") }}</span
    >
  </div>
</template>

<style scoped>
.organization-roles,
.organization-roles > div {
  display: grid;
  min-width: 0;
  gap: 2px;
}
.organization-roles small,
.organization-roles span {
  color: var(--muted);
}
</style>
