// Ответ ограничен последней страницей выделенного канала. Проверяем каждый
// пост отдельно, чтобы два уведомления не подменяли уведомление и результат.
export function mattermostPosts(
  posts: unknown,
  channelId: string,
  title: string,
  resultMarker: string,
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
    const notification = heading === `Kodex: «${title}»`;
    const mirror = heading === `Kodex: результат «${title}»`;
    if (post.message.includes(resultMarker) && !mirror)
      throw new Error("Result content outside approved mirror");
    if (!notification && !mirror) continue;
    if (
      !id ||
      !("id" in post) ||
      post.id !== id ||
      !("channel_id" in post) ||
      post.channel_id !== channelId ||
      ("delete_at" in post && post.delete_at !== 0)
    )
      throw new Error("Unexpected Mattermost post identity or state");
    if (notification) {
      if (lines.join("\n") !== "Состояние: завершено")
        throw new Error("Unexpected Mattermost run status");
      notifications++;
    } else {
      if (
        !/^Файлов: [1-9]\d*$/.test(lines.pop() ?? "") ||
        !lines.join("\n").includes(resultMarker)
      )
        throw new Error("Incomplete Mattermost result");
      results++;
    }
  }
  return { notifications, results };
}
