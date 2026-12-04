import { reactive, type ComputedRef } from "vue";
import { expect, it } from "vitest";
import { captureSetupState } from "@/test-utils/setup-harness";
import BrandingLogo from "./BrandingLogo.vue";

it("подставляет стандартный логотип после ошибки и принимает новый логотип", async () => {
  const broken = "data:image/png;base64,YnJva2Vu";
  const props = reactive<{ source?: string }>({ source: broken });
  const state = await captureSetupState(BrandingLogo, undefined, props);
  const imageSource = state.imageSource as ComputedRef<string>;
  const useDefaultLogo = state.useDefaultLogo as (event: Event) => void;

  function imageError(source: string): void {
    useDefaultLogo({
      currentTarget: { getAttribute: () => source },
    } as unknown as Event);
  }

  expect(imageSource.value).toBe(broken);
  imageError(broken);
  expect(imageSource.value).toBe("/logo.png");
  imageError("/logo.png");
  expect(imageSource.value).toBe("/logo.png");

  props.source = "data:image/png;base64,bmV3";
  expect(imageSource.value).toBe(props.source);
  imageError(broken);
  expect(imageSource.value).toBe(props.source);

  props.source = undefined;
  expect(imageSource.value).toBe("/logo.png");
});
