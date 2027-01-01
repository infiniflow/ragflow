---
sidebar_position: 3
sidebar_label: Manage User Accounts
title: Manage User Accounts
sidebar_custom_props: {
  categoryIcon: LucideUsers
}
---

# Manage User Accounts

## View and Search Users

User accounts are managed on the **Users** page. Administrators can view the user list, including `Email`, `Name`, `Status`, and `User type`.

Use the search box in the upper-right corner to search users by `Email` or `Name`. You can also filter `Active` or `Inactive` users by `Status`.

![View And Search Users](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/view_and_search_users_1.jpg)

![View And Search Users](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/view_and_search_users_2.jpg)

## Create a New User

To create an account for a new member, go to **Users** and click **New user**. The **New user** dialog contains `Email`, `Name`, `Password`, and `Confirm password`. `Name` is an optional display name shown in the UI and supports up to 100 characters; leading and trailing whitespace is removed. It has no Role selector. Set the account type separately from the **User type** column after creation if needed; see [Set Backend Administrator Identity](#set-backend-administrator-identity).

1. Go to the **Users** page.
2. Click **New user**.

   ![Open Users and click New user](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/create_a_new_user_1.jpg)

3. Enter the user's `Email` and, optionally, `Name`.
4. Enter the initial password.
5. Enter the same password again in `Confirm password`.

   ![Create new user form with Email, Password, Confirm password, and Confirm](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/create_a_new_user_2.jpg)

6. Click **Confirm** to create the account.

After creation, return to the user list and confirm that the account appears and that its status matches expectations. Then send the login information to the user through a secure channel.

**Caution:** `Email` must use a valid email format. After email verification is enabled, users must complete email verification before they can use the account normally. If email verification is not enabled, the system only validates the email format.

When creating a new user, the password and confirmation password must match. The frontend validation for the current create-user form requires at least 6 characters. Password reset requires a new password of at least 8 characters. In production environments, use a stronger unified password policy.

## Disable or Restore an Account

The `Status` field in the user list controls whether an account can log in to the system.

| Status | Meaning |
| --- | --- |
| `Active` | The account is enabled and can log in and use the system normally. |
| `Inactive` | The account is disabled. The user cannot log in, but the account and related data are retained. |

1. Go to the **Users** page and find the target user in the user list.
2. In the `Status` column of that user's row, click the current status dropdown and select `Active` or `Inactive` as needed.

![Disable Or Restore Accounts](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/disable_or_restore_accounts.jpg)

**Caution:** The currently logged-in administrator cannot disable their own account. Disabling an account does not delete user data; it only prevents the user from logging in. If you need to permanently remove a user, confirm that the account no longer needs to be retained before deleting it.

## Set Backend Administrator Identity

`User type` distinguishes `Normal` from `Superuser`. `Normal` is a regular user type. `Superuser` can enter the Admin UI and perform system-level management operations.

1. Find the target user on the **Users** page.
2. Open the selector in the `User type` column.
3. Select `Normal` or `Superuser`.
4. Wait for the system to submit the change and refresh the user list.

![Set Backend Administrator Identity](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/set_backend_administrator_identity.jpg)

**Caution:** The currently logged-in administrator cannot modify their own `Superuser` type in the list.

## Reset User Passwords

When a user forgets their password or must be forced to change it, administrators can reset another user's password from **Actions** in the user list. After the reset-password dialog opens, the page displays the target user's `Email` and requires `New password` and `Confirm new password`.

1. Find the target user on the **Users** page. Hover over the user row to display **Actions**, then click the reset-password button.
2. Confirm that the `Email` in the dialog is the target user.
3. Enter the new password and confirm it again.
4. Click **Change password**.

![Reset User Passwords](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/reset_user_passwords_1.jpg)

![Reset User Passwords](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/reset_user_passwords_2.jpg)

**Caution:** The currently logged-in administrator cannot reset their own password through list **Actions**.

## Delete Users

When a user no longer needs system access and related resources have been handed over, administrators can delete the user from **Actions** in the user list. Before deletion, the confirmation dialog scans the user’s resources and displays their email and a breakdown of SQL tables, object storage buckets, and Elasticsearch indexes. Expand each resource group to check its row or object count and estimated size.

Before deleting a user, set their account status to **Inactive**. If their user type is **Superuser**, change it to **Normal** first. The backend rejects deletion of active accounts and Superuser accounts.

1. Find the target user on the **Users** page and set **Status** to **Inactive**.
2. If **User type** is **Superuser**, change it to **Normal**.
3. Hover over the user row to display **Actions**, then click the delete button.
4. Wait for the resource scan to finish, then check the user's `Email` and review the reported resources.
5. Click **Delete** to delete the user.

The Admin API exposes `GET /api/v1/admin/users/{user_id}/delete-scan` for a read-only resource scan and `DELETE /api/v1/admin/users/{user_id}` for confirmed deletion. The deletion removes object storage and index data before committing SQL cleanup. If an external cleanup fails, the user record and SQL resource references remain available for a retry.

**Caution:** The currently logged-in administrator cannot delete their own account through list **Actions**.

Deleting a user is a high-risk operation. Before doing it, confirm whether the user's related data, Datasets, Agents, files, API keys, and business responsibilities have been handed over. If you only need to temporarily prevent login, change the account status to `Inactive` first.

## View User Details and Resource Impact

Click the detail button in **Actions** on the user list to enter the user detail page. The detail page displays the user's `Email`, account status, `Last login time`, `Create time`, `Last update time`, `Language`, `Is anonymous`, and `Is superuser`.

**Caution:** Before disabling, deleting, or downgrading `Superuser`, administrators should check the detail page to confirm whether the user still has important resources or recent login activity.

![View User Details And Resource Impact](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/view_user_details_and_resource_impact.jpg)
