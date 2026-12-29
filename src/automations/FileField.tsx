// The field of a file with a flow's code (R.C53): a file of 1 MiB at most, taken
// as text. One that is no text is refused; one with a fault in it is taken.
import { useRef, useState } from 'react';
import { Field, Input } from '@nalet/design-system';
import { words } from '../lib/automationsWords';
import { MOST_FILE, fileText, type FileRead } from '../lib/compare';

// onCode: the chosen file's text, null while there is none that is taken.
export function FileField({ onCode }: { onCode: (code: string | null) => void }) {
  const [error, setError] = useState<string>();
  // The last file that was chosen; an earlier one's reading comes too late.
  const last = useRef(0);

  async function chosen(file: File | undefined) {
    const mine = ++last.current;
    setError(undefined);
    onCode(null);
    if (!file) return;
    // Its size says it before a byte of it is read.
    const read: FileRead =
      file.size > MOST_FILE
        ? { refused: 'too-large' }
        : await file.arrayBuffer().then(
            (bytes) => fileText(new Uint8Array(bytes)),
            (): FileRead => ({ refused: 'unreadable' }),
          );
    if (mine !== last.current) return;
    if ('refused' in read) setError(words.leftOut[read.refused]);
    else onCode(read.code);
  }

  return (
    <Field label={words.new.file} error={error}>
      <Input type="file" accept=".yaml,.yml" onChange={(e) => void chosen(e.target.files?.[0])} />
    </Field>
  );
}
