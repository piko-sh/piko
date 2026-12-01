import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function contactSend(input) {
  return createActionBuilder("contact.Send", input);
}
export const action = {
  contact: {
    Send: contactSend
  }
};
registerActionFunction("contact.Send", contactSend);
