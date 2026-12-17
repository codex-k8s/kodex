<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref } from "vue";
import type { PDFDocumentProxy, PDFPageProxy, RenderTask } from "pdfjs-dist";

const props = defineProps<{
  pdf: PDFDocumentProxy;
  number: number;
  zoom: number;
  annotationMode: number;
}>();
const emit = defineEmits<{ unavailable: [] }>();
const canvas = ref<HTMLCanvasElement>();
const ready = ref(false);
let source: PDFPageProxy | undefined;
let task: RenderTask | undefined;
let disposed = false;
onMounted(async () => {
  try {
    source = await props.pdf.getPage(props.number);
    const target = canvas.value;
    if (disposed || !target) {
      source.cleanup();
      return;
    }
    const natural = source.getViewport({ scale: 1 });
    const scale = Math.min(
      (1.7 * props.zoom) / 100,
      2200 / Math.max(natural.width, 1),
      2700 / Math.max(natural.height, 1),
    );
    const viewport = source.getViewport({ scale });
    target.width = Math.ceil(viewport.width);
    target.height = Math.ceil(viewport.height);
    task = source.render({
      canvas: target,
      viewport,
      annotationMode: props.annotationMode,
    });
    await task.promise;
    if (target.isConnected) ready.value = true;
  } catch {
    if (!disposed) emit("unavailable");
  } finally {
    source?.cleanup();
  }
});
onBeforeUnmount(() => {
  disposed = true;
  task?.cancel();
});
</script>

<template>
  <canvas ref="canvas" role="img" :aria-busy="!ready" />
</template>
