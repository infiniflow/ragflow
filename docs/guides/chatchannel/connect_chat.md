---
sidebar_position: 3
title: Connect a Chat or Agent
sidebar_label: Connect a Chat or Agent
slug: /connect_chat_channel
sidebar_custom_props: {
  categoryIcon: LucideLink
}
---

# Connect a Chat or Agent

After adding a channel, connect it to a Chat assistant or Agent to handle incoming messages.

1. Open **Integrations > Chat channels** and find the channel.
2. Open its connection dialog.
3. Choose **Chat assistant** or **Agent**, then select the target.
4. Save and send a test message from the external platform.

![Connect a chat channel to a Chat or Agent](https://raw.githubusercontent.com/infiniflow/ragflow-docs/78dcfd707366b45934720c7abe480897f31ecbe7/images/chat-channel-connect-chat.jpg)

If the bot does not reply, check the selected target, channel status, and platform permissions. Test the target in RAGFlow as well.

Agents that require multiple structured inputs may ask the user to continue in RAGFlow. External chat messages cannot replace those input forms.
