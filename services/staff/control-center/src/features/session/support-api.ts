import {
  getSupportView,
  startSupportView,
  stopSupportView,
} from "@/shared/api/generated/openapi/sdk.gen";
import { mutate } from "@/shared/api/mutation";
import { unwrap } from "@/shared/api/problem";
import { requestSignal } from "@/shared/api/client";

export async function inspectSupportView() {
  return (
    await unwrap(getSupportView({ cache: "no-store", signal: requestSignal() }))
  ).data;
}
export async function enterSupportView(subjectRef: string, reason: string) {
  return (
    await mutate((headers) =>
      startSupportView({
        headers: { ...headers },
        body: { subjectRef, reason },
      }),
    )
  ).data;
}
export async function leaveSupportView(viewRef: string) {
  return (
    await mutate((headers) =>
      stopSupportView({ headers: { ...headers }, path: { viewRef } }),
    )
  ).data;
}
