const patterns = [
  /bearer\s+[a-z0-9._-]+/gi,
  /\b(?:(?:sk|pk|brz)[-_]|(?:ghp|gho|ghs)_)[A-Za-z0-9_-]{6,}\b/g,
  /(api[_-]?key|token|secret|password)\s*[:=]\s*[^\s,;"]+/gi,
  /[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/g,
  /\b1[3-9]\d{9}\b/g,
];

export const REDACTED = '[REDACTED]';

export function redactText(value) {
  let result = String(value ?? '');
  for (const pattern of patterns) result = result.replace(pattern, REDACTED);
  return result;
}

export function redactObject(value) {
  if (typeof value === 'string') return redactText(value);
  if (Array.isArray(value)) return value.map(redactObject);
  if (value && typeof value === 'object') {
    return Object.fromEntries(Object.entries(value).map(([key, item]) => [key, redactObject(item)]));
  }
  return value;
}
