/* 展示层格式化：账号邮箱脱敏、代理地址取主机。 */

export function maskEmail(email) {
  if (!email) return '未知账号';
  const at = email.indexOf('@');
  if (at < 0) {
    return email.length > 4 ? `${email.slice(0, 2)}***` : '***';
  }
  const local = email.slice(0, at);
  const domain = email.slice(at);
  const shown = local.length <= 2 ? local.slice(0, 1) : local.slice(0, 2);
  return `${shown}***${domain}`;
}

export function proxyHost(value) {
  if (!value) return '';
  try {
    const url = new URL(value.includes('://') ? value : `http://${value}`);
    return url.host || value;
  } catch {
    return value;
  }
}
