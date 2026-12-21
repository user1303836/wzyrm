export function nameForm() {
  return { name: '', busy: false, error: '' };
}

export async function submitName<T>(form: ReturnType<typeof nameForm>, create: (name: string) => Promise<T>) {
  const name = form.name.trim();
  if (!name || form.busy) return;
  form.busy = true;
  form.error = '';
  try {
    return { result: await create(name) };
  } catch (err) {
    form.error = err instanceof Error && err.message ? err.message : 'Could not save. Try again.';
  } finally {
    form.busy = false;
  }
}
