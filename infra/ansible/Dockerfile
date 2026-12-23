FROM python:3.12-slim

RUN pip install --no-cache-dir ansible-core==2.21.7

WORKDIR /work
ENTRYPOINT ["ansible-playbook"]
CMD ["--version"]
