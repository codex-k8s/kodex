// Четыре служебные строки проверены при выборе согласования. Дальше идёт
// ровно тот же left(run.result_summary, 4000), что и в снимке доставки.
export function mattermostMirrorResult(
  contextSummary: string,
  marker?: string,
) {
  const result = contextSummary.split("\n").slice(4).join("\n");
  if (
    !result.trim() ||
    Array.from(result).length > 4000 ||
    (marker !== undefined && !result.includes(marker))
  )
    throw new Error("Unexpected Mattermost approval result");
  return result;
}

// Ответ ограничен последней страницей выделенного канала. Проверяем каждый
// пост отдельно, чтобы два уведомления не подменяли уведомление и результат.
export function mattermostPosts(
  posts: unknown,
  channelId: string,
  title: string,
  resultMarker: string,
  approvedResult: string | null,
) {
  if (!posts || typeof posts !== "object" || Array.isArray(posts)) {
    throw new Error("Invalid Mattermost posts");
  }
  let notifications = 0;
  let results = 0;
  for (const [id, post] of Object.entries(posts as Record<string, unknown>)) {
    if (
      !post ||
      typeof post !== "object" ||
      !("message" in post) ||
      typeof post.message !== "string"
    )
      continue;
    const [heading, ...lines] = post.message.split(/\r?\n/);
    const status =
      heading === `Kodex: «${title}»`
        ? "Состояние: завершено"
        : heading === `Kodex: “${title}”`
          ? "State: succeeded"
          : null;
    const mirror =
      heading === `Kodex: результат «${title}»` ||
      heading === `Kodex: result for “${title}”`;
    if (post.message.includes(resultMarker) && !mirror)
      throw new Error("Result content outside approved mirror");
    if (!status && !mirror) continue;
    if (
      !id ||
      !("id" in post) ||
      post.id !== id ||
      !("channel_id" in post) ||
      post.channel_id !== channelId ||
      ("delete_at" in post && post.delete_at !== 0)
    )
      throw new Error("Unexpected Mattermost post identity or state");
    const body = lines.join("\n");
    if (status) {
      if (body !== status) throw new Error("Unexpected Mattermost run status");
      notifications++;
    } else {
      if (
        approvedResult === null ||
        !body.includes(resultMarker) ||
        body !== approvedResult.replaceAll("\r\n", "\n")
      )
        throw new Error("Unexpected Mattermost result");
      results++;
    }
  }
  return { notifications, results };
}
