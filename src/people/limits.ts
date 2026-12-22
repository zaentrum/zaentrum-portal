import { createContext, useContext } from 'react';
import { NOT_HELD_YET, type LimitName } from '../lib/people';

// Which limits the console leaves out: the list in lib/people.ts. The harness
// gives another one, so that both states of a limit are looked at and tested.
export const LeftOut = createContext<readonly LimitName[]>(NOT_HELD_YET);

export const useLeftOut = () => useContext(LeftOut);
