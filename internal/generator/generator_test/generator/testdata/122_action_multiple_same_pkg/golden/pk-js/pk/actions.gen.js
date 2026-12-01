import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function emailContact(input) {
  return createActionBuilder("email.Contact", input);
}
export function emailSubscribe(input) {
  return createActionBuilder("email.Subscribe", input);
}
export const action = {
  email: {
    Contact: emailContact,
    Subscribe: emailSubscribe
  }
};
registerActionFunction("email.Contact", emailContact);
registerActionFunction("email.Subscribe", emailSubscribe);
