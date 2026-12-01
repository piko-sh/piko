---
title: Adding interactivity
description: Build a reactive counter and a todo list with client-side components.
nav:
  sidebar:
    section: "tutorials"
    subsection: "learning-path"
    order: 20
---

# Adding interactivity

In this tutorial we build two reactive widgets that run entirely in the browser. The first is a counter that goes up each time you click it, and the second is a todo list that uses keyed loops and inline event handling.

<p align="center">
  <img src="../diagrams/tutorial-02-preview.svg"
       alt="Preview of the finished page: a browser showing a pp-counter widget on the left with an increment button and a current count of three, and a pp-todo widget on the right with checkboxes, items and an input to add more."
       width="500"/>
</p>

Before starting, finish the [Your first page](01-your-first-page.md) tutorial, so that you have a working Piko project with the dev server running.

## Step 1: Create a counter component

A client component lives in a `.pkc` file under `components/`, and its template name becomes the HTML tag you use on a page. Create `components/pp-counter.pkc`:

```pkc
<template name="pp-counter">
    <div class="counter">
        <p>Count: {{ state.count }}</p>
        <button p-on:click="increment">+1</button>
    </div>
</template>

<script lang="ts">
    const state = {
        count: 0 as number,
    };

    function increment() {
        state.count++;
    }
</script>

<style>
    .counter {
        display: flex;
        gap: 1rem;
        align-items: center;
        padding: 1rem;
        border: 1px solid #e5e7eb;
        border-radius: 0.5rem;
    }
    button {
        padding: 0.5rem 1rem;
        background: #6F47EB;
        color: white;
        border: none;
        border-radius: 0.25rem;
        cursor: pointer;
    }
</style>
```

## Step 2: Use the component on a page

Create `pages/counter.pk` to display the counter.

```piko
<template>
    <piko:partial is="layout" :server.page_title="'Counter demo'">
        <h1>Counter demo</h1>
        <p>Click the button to increment the counter:</p>

        <pp-counter></pp-counter>

        <p>
            This entire page is rendered on the server, but the counter
            lives on the client.
        </p>
    </piko:partial>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"
    layout "myapp/partials/layout.pk"
)

func Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {
    return piko.NoResponse{}, piko.Metadata{
        Title: "Counter demo",
    }, nil
}
</script>
```

Visit `http://localhost:8080/counter` and click the button. The "Count: 0" text changes to "Count: 1", "Count: 2" and so on, and no network request fires because the counter runs in the browser.

For the PKC format, `p-on:click`, `state` and `template name`, see the [client components reference](../reference/client-components.md). For why PK and PKC are separate, see [about reactivity](../explanation/about-reactivity.md).

## Step 3: Configure the component from the page

A component is more useful when the page can configure it, so we update `components/pp-counter.pkc` to accept `label` and `step` from attributes:

```pkc
<template name="pp-counter">
    <div class="counter">
        <p>{{ state.label }}: {{ state.count }}</p>
        <button p-on:click="increment">+{{ state.step }}</button>
    </div>
</template>

<script lang="ts">
    const state = {
        label: 'Count' as string,
        count: 0 as number,
        step: 1 as number,
    };

    function increment() {
        state.count += state.step;
    }
</script>
```

Then pass values from the page by replacing the `<pp-counter>` tag in `pages/counter.pk`:

```html
<pp-counter label="Visitors" count="100" step="5"></pp-counter>
```

When a tag attribute has the same name as a state field, PKC uses the attribute's value as that field's starting value. HTML attributes always arrive as strings, so the type annotations on the state literal (`as number`, `as string`) tell PKC which type to convert each value to. See [About reactivity](../explanation/about-reactivity.md) for the underlying model.

Reload `/counter`. The counter now reads "Visitors: 100" and each click adds 5. For the full state and attribute model, see the [client components reference](../reference/client-components.md).

## Step 4: Build a todo list

The second widget keeps a list of items in its state and re-renders the list whenever it changes. Create `components/pp-todo-list.pkc`:

```pkc
<template name="pp-todo-list">
    <div class="todo-list">
        <h2>{{ state.items.length }} items</h2>

        <form p-on:submit.prevent="add">
            <input type="text" p-model="state.draft" placeholder="What needs doing?" />
            <button type="submit">Add</button>
        </form>

        <ul>
            <li p-for="item in state.items" p-key="item.id">
                <input
                    type="checkbox"
                    :checked="item.done"
                    p-on:change="toggle(item.id)"
                />
                <span :class="item.done ? 'done' : ''">{{ item.text }}</span>
                <button p-on:click="remove(item.id)">Delete</button>
            </li>
        </ul>

        <p p-if="state.items.length == 0">No items yet. Add one above.</p>
    </div>
</template>

<script lang="ts">
    type Item = {
        id: number;
        text: string;
        done: boolean;
    };

    const state = {
        items: [] as Item[],
        draft: '' as string,
        nextId: 1 as number,
    };

    function add() {
        const text = state.draft.trim();
        if (text === '') {
            return;
        }
        state.items.push({ id: state.nextId, text, done: false });
        state.nextId++;
        state.draft = '';
    }

    function toggle(id: number) {
        const item = state.items.find(i => i.id === id);
        if (item) {
            item.done = !item.done;
        }
    }

    function remove(id: number) {
        state.items = state.items.filter(i => i.id !== id);
    }
</script>

<style>
    .done { text-decoration: line-through; opacity: 0.6; }
    form { display: flex; gap: 0.5rem; margin-bottom: 1rem; }
    input[type="text"] { flex: 1; padding: 0.5rem; }
    ul { list-style: none; padding: 0; }
    li { display: flex; gap: 0.5rem; align-items: center; padding: 0.25rem 0; }
</style>
```

## Step 5: Add the todo list to a page

Create `pages/todos.pk` to display the todo list.

```piko
<template>
    <piko:partial is="layout" :server.page_title="'Todo list'">
        <h1>Todo list</h1>
        <p>A reactive todo list rendered entirely on the client.</p>

        <pp-todo-list></pp-todo-list>
    </piko:partial>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"
    layout "myapp/partials/layout.pk"
)

func Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {
    return piko.NoResponse{}, piko.Metadata{Title: "Todo list"}, nil
}
</script>
```

Visit `http://localhost:8080/todos`, type "buy milk" and press Enter. A new item appears in the list, and the "No items yet" message disappears because the list is no longer empty. When you tick the checkbox the text gains a strikethrough, and when you click Delete the item vanishes.

For `p-for`, `p-key`, `p-model` and `p-on:submit.prevent`, see the [directives reference](../reference/directives.md).

## Step 6: Seed the list with initial items

To display items on the first render, update the `state` declaration in `components/pp-todo-list.pkc`.

```typescript
const state = {
    items: [
        { id: 1, text: 'Read the tutorial', done: true },
        { id: 2, text: 'Build something', done: false },
    ] as Item[],
    draft: '' as string,
    nextId: 100 as number,
};
```

Reload `/todos`, and the two seeded items appear as soon as the page loads. Adding, ticking and deleting work as before.

For how a component's starting state relates to rendering, see [about reactivity](../explanation/about-reactivity.md).

## Where to next

When you are ready, continue with one of these:

- Next tutorial: [Server actions and forms](03-server-actions-and-forms.md) introduces the server side and shows how a PKC component saves state back to the server.
- Reference: [Client components reference](../reference/client-components.md) for the full PKC file format, and the [directives reference](../reference/directives.md) for `p-on`, `p-if`, `p-for`, `p-key` and `p-model`.
- Explanation: [About reactivity](../explanation/about-reactivity.md) covers the rendering and hydration model.
- How-to: [Scope and bridge component CSS](../how-to/templates/scoped-css.md) and [choose between `p-if` and `p-show`](../how-to/templates/conditionals.md#choose-between-p-if-and-p-show).
- Runnable source: [`examples/scenarios/003_reactive_counter/`](../../examples/scenarios/003_reactive_counter/) and [`examples/scenarios/007_todo_app/`](../../examples/scenarios/007_todo_app/).
