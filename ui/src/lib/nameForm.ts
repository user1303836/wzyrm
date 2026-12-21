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

export function unchangedForm(event: SubmitEvent, fields: () => readonly unknown[]) {
  const form = event.currentTarget as HTMLFormElement;
  const submitted = fields();
  return () => {
    if (!form.isConnected) return false;
    const current = fields();
    return current.length === submitted.length && submitted.every((value, i) => value === current[i]);
  };
}

export function savedViewPatch(view: { name: string; query: string }, name: string, query: string) {
  return {
    ...(name === view.name ? {} : { name }),
    ...(query === view.query ? {} : { query })
  };
}
