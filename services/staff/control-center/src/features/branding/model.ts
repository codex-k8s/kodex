export const brandingLogoMaxBytes = 256 * 1024;
export const brandingLogoDimension = 256;

export function brandingLogoSource(png?: string): string {
  return png ? `data:image/png;base64,${png}` : "/logo.png";
}

export function previewBrandingFile(file: File): Promise<string> {
  const values = ["image/png", "image/jpeg"];
  if (
    !values.includes(file.type) ||
    !file.size ||
    file.size > brandingLogoMaxBytes
  )
    return Promise.reject(new Error("Unsupported branding image"));
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.addEventListener("error", () =>
      reject(new Error("Image read failed")),
    );
    reader.addEventListener("load", () => {
      if (typeof reader.result !== "string") {
        reject(new Error("Image content is unavailable"));
        return;
      }
      const dataUrl = reader.result;
      const decoded = new Image();
      decoded.addEventListener("error", () =>
        reject(new Error("Image decode failed")),
      );
      decoded.addEventListener("load", () => {
        if (
          decoded.naturalWidth > brandingLogoDimension ||
          decoded.naturalHeight > brandingLogoDimension
        ) {
          reject(new Error("Unsupported branding image dimensions"));
          return;
        }
        resolve(dataUrl);
      });
      decoded.src = dataUrl;
    });
    reader.readAsDataURL(file);
  });
}
