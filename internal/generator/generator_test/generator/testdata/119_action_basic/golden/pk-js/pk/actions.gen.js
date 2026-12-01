import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function emailContact(input) {
  return createActionBuilder("email.Contact", input);
}
export const action = {
  email: {
    Contact: emailContact
  }
};
registerActionFunction("email.Contact", emailContact);
