# Insider Smart Campaign Composer

A tool for creating SMS and email campaigns with AI. You describe who you want to reach and what you want to say. Claude suggests the audience and writes the messages, and nothing is sent until you approve it.

No real messages are sent. The users and the SMS/email service are fake.

> **In development:** right now you can write a brief, edit the texts, approve the campaign, and watch it being sent to the fake SMS/email service on a live dashboard. The texts come from a mock AI. The fake service fails now and then on purpose, and failed messages are retried. The dashboard shows this, and you can withdraw a person's consent there while a campaign is being sent.

## Start the project

You don't need an API key, and you don't need to install Go, Node or a database.

**1. Install Docker**

Install [Docker Desktop](https://www.docker.com/products/docker-desktop/), open it, and wait until it says it is running.

**2. Download the project**

With [Git](https://git-scm.com/downloads) installed, open a terminal and run:

```
git clone https://github.com/teomanyanmaz/insider-smart-campaign.git
cd insider-smart-campaign
```

Without Git, choose **Code → Download ZIP** on the GitHub page, unzip it, and open a terminal in that folder.

**3. Start it**

```
docker compose up --build
```

The first start can take a few minutes because Docker downloads what it needs. Keep this terminal open.

**4. Open it**

Go to **http://127.0.0.1:8080** in your browser. The **New campaign** page opens. To check the setup, open **System status** in the menu: the API and Database should both say **Working**. Numbers about the sending are at **http://127.0.0.1:8080/metrics**, in the Prometheus format.

## Stop the project

Press `Ctrl+C` in the terminal, then run:

```
docker compose down
```

Your data is kept for next time. To delete it and start fresh, run `docker compose down -v` instead.

## If something goes wrong

| Problem | What to do |
|---|---|
| "failed to connect to the docker API" or "Cannot connect to the Docker daemon" | Docker isn't running. Open Docker Desktop, wait until it is ready, and try again. |
| "port is already allocated" or "address already in use" | Another program is using port 8080. Create a file named `.env` in the project folder containing `API_PORT=8090`, start again, and open http://127.0.0.1:8090. |
| "no configuration file provided" | The terminal is in the wrong folder. Go to the folder that contains `compose.yml`. |
| The page doesn't open | Run `docker compose ps` in a second terminal. `api` and `db` should both say "healthy". If not, `docker compose logs` shows why. |

## Run the tests

The tests also need only Docker:

```
make test
```

If you don't have `make`, run these one by one:

```
docker compose -f compose.test.yml run --build --rm web-test
docker compose -f compose.test.yml run --build --rm go-test
docker compose -f compose.test.yml down -v
```

## Limitations

- The mock AI only knows common phrases. It can miss a description of people without telling you, so check the rule and the counts before you approve.
- There is no login, and the app is meant to run only on your own computer. A malicious website could reach it with a trick called DNS rebinding while it is running.
