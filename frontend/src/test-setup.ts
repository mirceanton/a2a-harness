/**
 * Vitest setup for the jsdom environment. jsdom (31.x) ships HTMLDialogElement with the `open`
 * property but without show()/showModal()/close(); components using native dialogs (ShareDialog,
 * the chat history actions) need these stand-ins. They manage the open attribute and fire `close`;
 * focus trapping, inertness and the backdrop are browser behavior and are not emulated here.
 */
if (typeof HTMLDialogElement !== "undefined") {
  const proto = HTMLDialogElement.prototype;
  if (!proto.showModal) {
    proto.show = function () {
      this.setAttribute("open", "");
    };
    proto.showModal = function () {
      this.setAttribute("open", "");
    };
    proto.close = function (returnValue?: string) {
      if (!this.hasAttribute("open")) return;
      if (returnValue !== undefined) this.returnValue = returnValue;
      this.removeAttribute("open");
      this.dispatchEvent(new Event("close"));
    };
  }
}
