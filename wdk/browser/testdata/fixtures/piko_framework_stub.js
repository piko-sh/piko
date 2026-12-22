const listeners = new Map();

function listenersFor(name) {
  if (!listeners.has(name)) {
    listeners.set(name, []);
  }
  return listeners.get(name);
}

export const bus = {
  emit(name, detail) {
    for (const listener of [...listenersFor(name)]) {
      listener(detail);
    }
  },
  on(name, listener) {
    listenersFor(name).push(listener);
    return () => {
      const list = listenersFor(name);
      list.splice(list.indexOf(listener), 1);
    };
  },
  once(name, listener) {
    const wrapper = (detail) => {
      const list = listenersFor(name);
      list.splice(list.indexOf(wrapper), 1);
      listener(detail);
    };
    listenersFor(name).push(wrapper);
    return () => {
      const list = listenersFor(name);
      list.splice(list.indexOf(wrapper), 1);
    };
  },
};

function partial(name) {
  const element = document.querySelector('[partial_name="' + name + '"]');
  return {
    element,
    async reload(data) {
      element.dataset.reloaded = JSON.stringify(data);
    },
    async reloadWithOptions(options) {
      element.dataset.reloadedWith = JSON.stringify(options);
    },
  };
}

function patchPartial(html, selector) {
  const parsed = new DOMParser().parseFromString(html, 'text/html');
  const replacement = parsed.querySelector(selector);
  const current = document.querySelector(selector);
  if (replacement && current) {
    current.innerHTML = replacement.innerHTML;
  }
}

export const piko = { bus, partial, patchPartial };
