import ru from "./employee.ru.tmpl?raw";
import en from "./employee.en.tmpl?raw";

// Имена, описания и настройки подставляет сервер один раз, после разбора шаблона.
export function employeeTemplate(locale: string): string {
  return (locale.startsWith("ru") ? ru : en).trim();
}
