/** Stores events in arrival order. */
const receivedEvents: Event[] = [];

/** Records a p-on event. */
export function clearQuestionError(event: Event) { receivedEvents.push(event); }

/** Returns the shared array of recorded events. */
export function getReceivedEvents(): Event[] { return receivedEvents; }

/** Clears the shared event array. */
export function resetReceivedEvents() { receivedEvents.length = 0; }
